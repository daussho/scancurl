package main

import (
	"reflect"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestScan(t *testing.T) {
	tests := []struct {
		name, script string
		dialect      syntax.LangVariant
		want         []finding
		parseError   bool
	}{
		{"benign", "#!/bin/sh\necho ok\n", syntax.LangPOSIX, nil, false},
		{"comment and quoted text", "# curl x | sh\nprintf '%s' 'eval rm -rf /'\n", syntax.LangPOSIX, nil, false},
		{"heredoc", "cat <<'EOF'\nrm file\nEOF\n", syntax.LangPOSIX, nil, false},
		{"download only", "curl https://example.com | head\n", syntax.LangPOSIX, nil, false},
		{"shell only", "printf hi | sh\n", syntax.LangPOSIX, nil, false},
		{"nonadjacent pipe", "curl x | cat | sh\n", syntax.LangPOSIX, nil, false},
		{"multiline pipeline", "echo start\n'curl' x |\n /bin/bash | cat\n", syntax.LangPOSIX,
			[]finding{{2, "download-to-shell", "passes a download directly to a shell"}}, false},
		{"nested pipeline", "out=$(wget -O- x | dash)\n", syntax.LangPOSIX,
			[]finding{{1, "download-to-shell", "passes a download directly to a shell"}}, false},
		{"bash pipe all", "curl x |& zsh\n", syntax.LangBash,
			[]finding{{1, "download-to-shell", "passes a download directly to a shell"}}, false},
		{"quoted eval", "\"eval\" \"$cmd\"\n", syntax.LangPOSIX,
			[]finding{{1, "eval", "eval executes arguments as shell code"}}, false},
		{"multiple deletions", "/bin/rm -rf \"$dir\"\nunlink file\nrmdir empty\n", syntax.LangPOSIX,
			[]finding{
				{1, "file-deletion", "calls rm to remove files or directories"},
				{2, "file-deletion", "calls unlink to remove files or directories"},
				{3, "file-deletion", "calls rmdir to remove files or directories"},
			}, false},
		{"find delete", "find . -name '*.tmp' \\\n '-delete'\n", syntax.LangPOSIX,
			[]finding{{2, "file-deletion", "uses find -delete to remove matching files or directories"}}, false},
		{"find print", "find . -name '*.tmp' -print\n", syntax.LangPOSIX, nil, false},
		{"dynamic command", "\"$cmd\" file\n", syntax.LangPOSIX, nil, false},
		{"dynamic find option", "find . \"$action\"\n", syntax.LangPOSIX, nil, false},
		{"ANSI-C quoted command", "$'echo' ok\n", syntax.LangBash, nil, false},
		{"grouped pipeline source", "{ echo ok; } | bash\n", syntax.LangPOSIX, nil, false},
		{"multiple shell statements before pipeline", "echo ok && curl x | sh\n", syntax.LangPOSIX,
			[]finding{{1, "download-to-shell", "passes a download directly to a shell"}}, false},
		{"assignment", "name=rm\n", syntax.LangPOSIX, nil, false},
		{"bash array", "a=(one two)\n", syntax.LangBash, nil, false},
		{"bash array in sh", "a=(one two)\n", syntax.LangPOSIX, nil, true},
		{"broken syntax", "if true; then\n", syntax.LangPOSIX, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := scan([]byte(tt.script), tt.dialect)
			if (err != nil) != tt.parseError {
				t.Fatalf("scan error = %v, want error: %t", err, tt.parseError)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("findings = %#v, want %#v", got, tt.want)
			}
		})
	}
}
