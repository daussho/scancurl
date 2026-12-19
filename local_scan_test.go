package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunLocalScan(t *testing.T) {
	tests := []struct {
		name, script string
		options      []string
		wantCode     int
		wantMessages []string
	}{
		{"clean", "#!/bin/sh\necho ok\n", nil, 0, []string{"scan passed: no blocking findings"}},
		{"findings", "#!/bin/sh\necho ok\nrm file\n", nil, 1,
			[]string{"line 3 [file-deletion]", "scan failed: blocking findings (1)"}},
		{"archive flow", "curl -o bundle.tar https://example.com/bundle.tar\ntar -xf bundle.tar -C out\n./out/tool\n", nil, 1,
			[]string{"line 3 [download-extract-execute]", "at line 2", "by curl at line 1"}},
		{"bash shebang", "#!/usr/bin/env bash\nitems=(a b)\n", nil, 0, []string{"scan passed"}},
		{"manual Bash", "items=(a b)\n", []string{"-shell", "bash"}, 0, []string{"scan passed"}},
		{"manual sh", "#!/bin/bash\nitems=(a b)\n", []string{"-shell", "sh"}, 1, []string{"could not parse"}},
		{"bad syntax", "if true; then\n", nil, 1, []string{"could not parse"}},
		{"unsupported shebang", "#!/bin/python3\n", nil, 1, []string{"unsupported shebang interpreter"}},
		{"empty", "", nil, 1, []string{"empty script"}},
		{"whitespace only", "\n\t ", nil, 1, []string{"empty script"}},
		{"exact limit", "#" + strings.Repeat("x", maxScriptBytes-1), nil, 0, []string{"scan passed"}},
		{"over limit", "#" + strings.Repeat("x", maxScriptBytes), nil, 1, []string{"script exceeds"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir) // Local scanning must work without curl or a shell.
			file := filepath.Join(dir, "local install.sh")
			if err := os.WriteFile(file, []byte(tt.script), 0600); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"scan"}, tt.options...)
			args = append(args, file)
			var stdout, stderr bytes.Buffer
			got := run(args, &stdout, &stderr, func() bool {
				t.Fatal("local scan requested confirmation")
				return false
			})
			if got != tt.wantCode || stdout.Len() != 0 {
				t.Fatalf("exit = %d, stdout has %d bytes, stderr = %q", got, stdout.Len(), stderr.String())
			}
			if !strings.HasPrefix(stderr.String(), "scancurl: [~] Reading local file\n") {
				t.Errorf("missing local read start in progress: %q", stderr.String())
			}
			for _, message := range tt.wantMessages {
				if !strings.Contains(stderr.String(), message) {
					t.Errorf("stderr = %q, want %q", stderr.String(), message)
				}
			}
		})
	}
}

func TestLocalScanPathAndUsageErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	tests := []struct {
		name    string
		args    []string
		code    int
		message string
	}{
		{"help", []string{"-h"}, 0, "Usage: scancurl scan"},
		{"no path", nil, 2, "Usage: scancurl scan"},
		{"too many paths", []string{"one", "two"}, 2, "Usage: scancurl scan"},
		{"invalid shell flag", []string{"-shell", "ksh", "file"}, 2, "Usage: scancurl scan"},
		{"curl flag", []string{"-f", "file"}, 2, "flag provided but not defined"},
		{"missing file", []string{filepath.Join(dir, "missing.sh")}, 1, "could not read local script"},
		{"directory", []string{dir}, 1, "is not a regular file"},
		{"URL is not fetched", []string{"https://example.com/install.sh"}, 1, "could not read local script"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"scan"}, tt.args...)
			code := run(args, &stdout, &stderr, denyProceed)
			if code != tt.code || stdout.Len() != 0 || !strings.Contains(stderr.String(), tt.message) {
				t.Errorf("exit = %d, stdout = %q, stderr = %q; want exit %d, empty stdout, stderr containing %q",
					code, stdout.String(), stderr.String(), tt.code, tt.message)
			}
		})
	}
}
