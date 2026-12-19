package main

import (
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestMktempCleanup(t *testing.T) {
	const create = "temp=$(mktemp -d)\n"
	const remove = "rm -rf -- \"$temp\"\n"
	tests := []struct {
		name, script string
		want         int
	}{
		{"temporary directory", create + remove, 0},
		{"temporary file and braces", "temp=$(mktemp)\nrm -f -- \"${temp}\"\n", 0},
		{"absolute template", "temp=$(mktemp -d -- '/tmp/scancurl.XXXXXX')\n" + remove, 0},
		{"installer compound flow", `install() {
	local temp
	local install_dir="$HOME/.local/share/video-compress"
	local elevate=()
	"${elevate[@]}" apt-get --version
	temp=$(mktemp -d "$install_dir/.install-XXXXXX")
	trap 'rm -rf -- "$temp"' EXIT
	if [ -n "$source" ]; then
		(cd "$source" && go build -o "$temp/vcompress")
	else
		curl -fsSL "$url" -o "$temp/vcompress"
	fi
	mv "$temp/vcompress" "$install_dir/vcompress"
	rm -rf -- "$temp"
	trap - EXIT
}
install "$@"
`, 0},
		{"important absolute path", create + remove + "rm -rf -- \"$HOME/Documents\"\n", 1},
		{"reassigned", create + "temp=$HOME\n" + remove, 1},
		{"conditional reassignment", create + "if true; then temp=$HOME; fi\n" + remove, 1},
		{"assignment only in branch", "if true; then " + create + "fi\n" + remove, 1},
		{"assignment in another scope", "make() { " + create + "}\n" + remove, 1},
		{"loop writes target", create + "for temp in \"$HOME\"; do :; done\n" + remove, 1},
		{"parameter assignment", create + ": \"${temp:=$HOME}\"\n" + remove, 1},
		{"arithmetic assignment", create + "((temp = 1))\n" + remove, 1},
		{"nameref", create + "local -n ref=temp\nref=$HOME\n" + remove, 1},
		{"read into target", create + "read temp\n" + remove, 1},
		{"printf into target", create + "printf -v temp %s \"$HOME\"\n" + remove, 1},
		{"source can change target", create + "source ./config\n" + remove, 1},
		{"dynamic command after creation", create + "\"$cmd\" temp\n" + remove, 1},
		{"working directory changes", create + "cd /other\n" + remove, 1},
		{"trap can change target", create + "trap 'temp=$HOME' DEBUG\n" + remove, 1},
		{"quoted target can be replaced", create + "mv -T \"$HOME\" \"$temp\"\n" + remove, 1},
		{"before creation", remove + create, 1},
		{"unquoted target", create + "rm -rf -- $temp\n", 1},
		{"second target", create + "rm -rf -- \"$temp\" \"$HOME\"\n", 1},
		{"parent path", create + "rm -rf -- \"$temp/..\"\n", 1},
		{"expanded fallback", create + "rm -rf -- \"${temp:-$HOME}\"\n", 1},
		{"no end of options", create + "rm -rf \"$temp\"\n", 1},
		{"mktemp dry run", "temp=$(mktemp -u)\n" + remove, 1},
		{"mixed substitution", "temp=$(mktemp -d; printf /home)\n" + remove, 1},
		{"mktemp overridden", "mktemp() { echo /home; }\n" + create + remove, 1},
		{"repeat cleanup", create + remove + remove, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings, err := scan([]byte(tt.script), syntax.LangBash)
			if err != nil {
				t.Fatal(err)
			}
			if len(findings) != tt.want {
				t.Fatalf("findings = %#v, want %d", findings, tt.want)
			}
			for _, finding := range findings {
				if finding.rule != "file-deletion" {
					t.Errorf("finding = %#v, want file-deletion", finding)
				}
			}
		})
	}
}
