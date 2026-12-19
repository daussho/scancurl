package main

import (
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestArtifactCleanup(t *testing.T) {
	const download = "curl -o ./bin/tool.zip https://example.com/tool.zip || exit 1\n"
	const extract = "unzip -oqd ./bin ./bin/tool.zip || exit 1\n"
	const move = "mv ./bin/tool-linux/tool ./bin/tool || exit 1\n"
	const cleanup = "rm -r ./bin/tool-linux ./bin/tool.zip\n"
	const setup = download + extract + move
	tests := []struct {
		name, script string
		want         int
	}{
		{"archive and staging cleanup", setup + cleanup, 0},
		{"only staging cleanup", setup + "rm -rf -- ./bin/tool-linux\n", 0},
		{"only archive cleanup", download + extract + "rm -f -- ./bin/tool.zip\n", 0},
		{"archive cleanup reversed", setup + "rm -r -- ./bin/tool.zip ./bin/tool-linux\n", 0},
		{"guarded tar cleanup", strings.ReplaceAll(download, "tool.zip", "tool.tar.gz") +
			"tar -xzf ./bin/tool.tar.gz -C ./bin || exit 1\n" + move +
			"rm -r ./bin/tool-linux ./bin/tool.tar.gz\n", 0},
		{"symbolic installer paths and failure helper", `fail() {
	echo "error: $*" >&2
	exit 1
}
case "$platform" in
	linux) target=linux-x64 ;;
	*) target=darwin-aarch64 ;;
esac
target="$target-profile"
bin_dir=$install_dir/bin
exe=$bin_dir/tool
if [ ! -d "$bin_dir" ]; then
	mkdir -p "$bin_dir" || fail missing
fi
curl --fail --location --output "$exe.zip" "$url" || fail download
unzip -oqd "$bin_dir" "$exe.zip" || fail extract
mv "$bin_dir/tool-$target/$exe_name" "$exe" || fail move
chmod +x "$exe" || fail permissions
rm -r "$bin_dir/tool-$target" "$exe.zip"
`, 0},
		{"extra target", setup + "rm -r ./bin/tool-linux ./bin/tool.zip \"$HOME/Documents\"\n", 1},
		{"other deletion after cleanup", setup + cleanup + "rm -r \"$HOME/Documents\"\n", 1},
		{"final binary", setup + "rm -r ./bin/tool-linux ./bin/tool\n", 1},
		{"parent directory", setup + "rm -r ./bin/tool-linux/.. ./bin/tool.zip\n", 1},
		{"extraction directory itself", setup + "rm -r ./bin ./bin/tool.zip\n", 1},
		{"different staging directory", setup + "rm -r ./bin/tool-other ./bin/tool.zip\n", 1},
		{"different archive", setup + "rm -r ./bin/tool-linux ./bin/other.zip\n", 1},
		{"same prefix but different path", setup + "rm -r ./bin/tool-linux-other ./bin/tool.zip\n", 1},
		{"no extraction", download + "rm -f ./bin/tool.zip\n", 1},
		{"no move establishing staging folder", download + extract + cleanup, 1},
		{"arbitrary downloaded file", "curl -o ./bin/important.txt https://example.com/data || exit 1\nrm -f ./bin/important.txt\n", 1},
		{"download has no failure guard", strings.TrimSuffix(download, " || exit 1\n") + "\n" + extract + move + cleanup, 1},
		{"ignored download failure", strings.Replace(download, "exit 1", "true", 1) + extract + move + cleanup, 1},
		{"ignored extraction failure", download + strings.Replace(extract, "exit 1", "true", 1) + move + cleanup, 1},
		{"move does not establish target", download + extract + strings.Replace(move, "./bin/tool ||", "./other/tool ||", 1) + cleanup, 1},
		{"recursive archive only", setup + "rm -rf ./bin/tool.zip\n", 1},
		{"intervening unknown command", setup + "update_paths\n" + cleanup, 1},
		{"second extraction invalidates staging", setup + extract + cleanup, 1},
		{"unsafe platform component", "dir=./bin\n" +
			"target=latest\ntarget=$external\n" + download + extract +
			"mv \"./bin/tool-$target/tool\" ./bin/tool || exit 1\nrm -r \"./bin/tool-$target\" ./bin/tool.zip\n", 1},
		{"assigned archive path can change in a branch", "exe=./bin/tool\nif unknown; then exe=$HOME/important; fi\n" +
			"curl -o \"$exe.zip\" https://example.com/tool.zip || exit 1\n" +
			"unzip -d ./bin \"$exe.zip\" || exit 1\n" +
			"mv ./bin/tool-linux/tool \"$exe\" || exit 1\nrm -r ./bin/tool-linux \"$exe.zip\"\n", 1},
		{"fake curl function", "curl() { echo fake; }\n" + setup + cleanup, 1},
		{"different curl executable", strings.Replace(download, "curl ", "./curl ", 1) + extract + move + cleanup, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := scan([]byte(tt.script), syntax.LangBash)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tt.want {
				t.Fatalf("findings = %#v, want %d", got, tt.want)
			}
			for _, finding := range got {
				if finding.rule != "file-deletion" {
					t.Errorf("finding = %#v, want file-deletion", finding)
				}
			}
		})
	}
}
