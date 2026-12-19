package main

import (
	"fmt"
	"reflect"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestDownloadThenExecute(t *testing.T) {
	tests := []struct {
		name, script string
		downloadLine uint
		executeLine  uint
	}{
		{"same literal path", "curl -o tool https://example.com/tool\nchmod +x tool\n./tool arg\n", 1, 3},
		{"multiline command", "# comment\ncurl -fsSL \\\n  -o \"$dir/tool\" https://example.com/tool\nchmod +x \"$dir/tool\"\n\"${dir}/tool\"\n", 2, 5},
		{"quoted path containing spaces", "curl --output 'my tool' https://example.com/tool\n./'my tool'\n", 1, 2},
		{"shell interpreter", "curl -fsSLo \"$file\" \"$url\"\nbash -eu -- \"${file}\" arg\n", 1, 2},
		{"function", "install() {\n curl --output=./tool https://example.com/tool\n /bin/sh tool\n}\n", 2, 3},
		{"attached short option", "curl -o/tmp/tool https://example.com/tool\n/tmp/tool\n", 1, 2},
		{"attached short option and variable", "curl -fsSLo\"$file\" https://example.com/tool\nsh \"$file\"\n", 1, 2},
		{"attached long option and variable", "curl --output=\"$file\" https://example.com/tool\nsh \"$file\"\n", 1, 2},
		{"and chain", "curl -o ./tool https://example.com/tool && chmod +x ./tool && ./tool\n", 1, 1},
		{"second download used", "curl -o tool 'https://example.com/old'\ncurl -o tool 'https://example.com/new'\n./tool\n", 2, 3},
		{"different path", "curl -o tool https://example.com/tool\n./other\n", 0, 0},
		{"bare command could resolve through PATH", "curl -o tool https://example.com/tool\ntool\n", 0, 0},
		{"download only", "curl -o tool https://example.com/tool\nchmod +x tool\n", 0, 0},
		{"reference as an argument", "curl -o tool https://example.com/tool\necho ./tool\n", 0, 0},
		{"shell command string", "curl -o tool https://example.com/tool\nsh -c tool\n", 0, 0},
		{"shell stdin", "curl -o tool https://example.com/tool\nsh -s tool\n", 0, 0},
		{"changed variable", "curl -o \"$file\" https://example.com/tool\nfile=/somewhere/else\nsh \"$file\"\n", 0, 0},
		{"changed directory", "curl -o tool https://example.com/tool\ncd another\n./tool\n", 0, 0},
		{"file replaced", "curl -o tool https://example.com/tool\nmv other tool\n./tool\n", 0, 0},
		{"output overrides tracking", "curl -o tool https://example.com/tool\ncurl --output-dir other -o tool https://example.com/tool\n./tool\n", 0, 0},
		{"curl option consumes matching word", "curl --header -o https://example.com/tool\n./tool\n", 0, 0},
		{"different scope", "curl -o tool https://example.com/tool\nrun() { ./tool; }\n", 0, 0},
		{"background download", "curl -o tool https://example.com/tool &\n./tool\n", 0, 0},
		{"stdout is no file", "curl -o - https://example.com/tool\n./-\n", 0, 0},
		{"different symbolic parameters", "curl -o \"$dir/tool\" https://example.com/tool\n\"$other/tool\"\n", 0, 0},
		{"variable text is distinct from expansion", "curl -o '$file' https://example.com/tool\nsh \"$file\"\n", 0, 0},
		{"control flow invalidates provenance", "curl -o tool https://example.com/tool\nif ok; then tool=elsewhere; fi\n./tool\n", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := scan([]byte(tt.script), syntax.LangBash)
			if err != nil {
				t.Fatal(err)
			}
			var want []finding
			if tt.downloadLine != 0 {
				want = []finding{{
					tt.executeLine, "download-then-execute",
					fmt.Sprintf("executes a file downloaded by curl at line %d", tt.downloadLine),
				}}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("findings = %#v, want %#v", got, want)
			}
		})
	}
}
