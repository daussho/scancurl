package main

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestScriptDialect(t *testing.T) {
	tests := []struct {
		name, script, mode string
		want               syntax.LangVariant
		errorText          string
	}{
		{"default POSIX", "echo ok\n", "auto", syntax.LangPOSIX, ""},
		{"direct sh", "#!/bin/sh\n", "auto", syntax.LangPOSIX, ""},
		{"direct Bash with option", "#! /bin/bash -e\n", "auto", syntax.LangBash, ""},
		{"env Bash CRLF", "#!/usr/bin/env bash\r\n", "auto", syntax.LangBash, ""},
		{"env sh", "#!/usr/bin/env sh\n", "auto", syntax.LangPOSIX, ""},
		{"env split", "#!/usr/bin/env -S bash -eu\n", "auto", syntax.LangBash, ""},
		{"env long split", "#!/usr/bin/env --split-string bash -eu\n", "auto", syntax.LangBash, ""},
		{"first line only", "\n#!/bin/bash\n", "auto", syntax.LangPOSIX, ""},
		{"unknown interpreter", "#!/usr/bin/env python3\n", "auto", 0, "unsupported shebang interpreter"},
		{"empty shebang", "#!\n", "auto", 0, "does not specify an interpreter"},
		{"empty env split", "#!/usr/bin/env -S\n", "auto", 0, "does not specify an interpreter"},
		{"explicit Bash", "#!/bin/sh\n", "bash", syntax.LangBash, ""},
		{"explicit sh", "#!/bin/bash\n", "sh", syntax.LangPOSIX, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := scriptDialect([]byte(tt.script), tt.mode)
			if tt.errorText != "" {
				if err == nil || !strings.Contains(err.Error(), tt.errorText) {
					t.Fatalf("error = %v, want %q", err, tt.errorText)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("dialect = %v, error = %v, want %v", got, err, tt.want)
			}
		})
	}
}

func TestExpandCurlFlags(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"combined", []string{"-fsSL", "https://example.com"}, []string{"-f", "-s", "-S", "-L", "https://example.com"}},
		{"mixed", []string{"-shell", "bash", "-SL", "-f"}, []string{"-shell", "bash", "-S", "-L", "-f"}},
		{"equals", []string{"--shell=bash", "-sL"}, []string{"--shell=bash", "-s", "-L"}},
		{"invalid group", []string{"-fsSLk"}, []string{"-fsSLk"}},
		{"invalid shell value remains intact", []string{"--shell", "-fsSL"}, []string{"--shell", "-fsSL"}},
		{"end of flags", []string{"-f", "--", "-fsSL"}, []string{"-f", "--", "-fsSL"}},
		{"positional boundary", []string{"https://example.com", "-fsSL"}, []string{"https://example.com", "-fsSL"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := expandCurlFlags(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("expandCurlFlags(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestReportFindings(t *testing.T) {
	cleanup := finding{161, "file-deletion", "cleanup"}
	tests := []struct {
		name         string
		findings     []finding
		reviewedBun  bool
		wantBlocked  bool
		wantMessages []string
	}{
		{"no findings", nil, false, false, nil},
		{"unreviewed cleanup", []finding{cleanup}, false, true, []string{"finding at line 161"}},
		{"reviewed cleanup", []finding{cleanup}, true, false, nil},
		{"other line", []finding{{162, "file-deletion", "another deletion"}}, true, true, []string{"finding at line 162"}},
		{"other rule at same line", []finding{cleanup, {161, "eval", "executes code"}}, true, true,
			[]string{"finding at line 161 [eval]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if got := reportFindings(&stderr, tt.findings, tt.reviewedBun); got != tt.wantBlocked {
				t.Errorf("blocked = %t, want %t", got, tt.wantBlocked)
			}
			if len(tt.wantMessages) == 0 && stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty stderr", stderr.String())
			}
			for _, message := range tt.wantMessages {
				if !strings.Contains(stderr.String(), message) {
					t.Errorf("stderr = %q, want %q", stderr.String(), message)
				}
			}
		})
	}
}

func TestBunReviewRejectsUnrecognizedContent(t *testing.T) {
	for _, rawURL := range []string{"https://bun.sh/install", "https://bun.sh/install?v=1", "https://example.com/install"} {
		t.Run(rawURL, func(t *testing.T) {
			source, err := url.Parse(rawURL)
			if err != nil {
				t.Fatal(err)
			}
			if isReviewedBunInstaller(source, []byte("#!/bin/bash\nrm file\n")) {
				t.Fatal("unrecognized installer received the reviewed cleanup exception")
			}
		})
	}
}

func TestRunInvalidUsage(t *testing.T) {
	tests := []struct {
		name string
		args []string
		code int
		text string
	}{
		{"help", []string{"-h"}, 0, "Usage"},
		{"missing URL", nil, 2, "Usage"},
		{"multiple URLs", []string{"https://example.com", "https://other.example"}, 2, "Usage"},
		{"unsupported flag", []string{"-fsSLk", "https://example.com"}, 2, "flag provided but not defined"},
		{"unsupported dialect", []string{"-shell", "zsh", "https://example.com"}, 2, "Usage"},
		{"HTTP", []string{"http://example.com"}, 2, "expected one HTTPS URL"},
		{"missing host", []string{"https:///install"}, 2, "expected one HTTPS URL"},
		{"credentials", []string{"https://user:password@example.com"}, 2, "without embedded credentials"},
		{"malformed", []string{"https://example.com/%zz"}, 2, "expected one HTTPS URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr, denyProceed); code != tt.code || stdout.Len() != 0 || !strings.Contains(stderr.String(), tt.text) {
				t.Errorf("exit = %d, stdout = %q, stderr = %q; want exit %d, empty stdout, stderr containing %q",
					code, stdout.String(), stderr.String(), tt.code, tt.text)
			}
		})
	}
}

// The fake curl returns fixture bytes and records arguments without any network or script execution.
func fakeCurl(t *testing.T) (fixture, arguments string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake curl uses a POSIX shell")
	}
	dir := t.TempDir()
	fixture = filepath.Join(dir, "fixture")
	arguments = filepath.Join(dir, "arguments")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$SCAN_TEST_ARGUMENTS\"\ncat \"$SCAN_TEST_FIXTURE\"\nexit \"$SCAN_TEST_EXIT\"\n"
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SCAN_TEST_ARGUMENTS", arguments)
	t.Setenv("SCAN_TEST_FIXTURE", fixture)
	t.Setenv("SCAN_TEST_EXIT", "0")
	return fixture, arguments
}

func TestRunDownloadAndScan(t *testing.T) {
	const source = "https://example.com/install"
	tests := []struct {
		name, script string
		options      []string
		curlExit     string
		code         int
		stderr       string
	}{
		{"original bytes", "#!/bin/sh\n  echo hi \n#", nil, "0", 0, ""},
		{"exact size limit", "#" + strings.Repeat("x", maxScriptBytes-1), nil, "0", 0, ""},
		{"automatic Bash", "#!/usr/bin/env bash\na=(b)\n", nil, "0", 0, ""},
		{"explicit Bash", "a=(b)\n", []string{"-shell", "bash"}, "0", 0, ""},
		{"original flags", "echo ok\n", []string{"-f", "-s", "-S", "-L"}, "0", 0, ""},
		{"unknown shell", "#!/bin/zsh\necho hi\n", nil, "0", 1, "unsupported shebang interpreter"},
		{"parse fails", "echo ok\nif true; then\n", nil, "0", 1, "could not parse"},
		{"deletion blocks all bytes", "echo ok\nrm file\n", nil, "0", 1, "line 2 [file-deletion]"},
		{"multiple findings", "rm file\neval something\n", nil, "0", 1, "line 2 [eval]"},
		{"download fails after valid bytes", "echo ok\n", nil, "18", 1, "download failed"},
		{"empty", "", nil, "0", 1, "empty response"},
		{"whitespace only", " \n\t", nil, "0", 1, "empty response"},
		{"over limit", strings.Repeat("x", maxScriptBytes+1), nil, "0", 1, "script exceeds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture, captured := fakeCurl(t)
			t.Setenv("SCAN_TEST_EXIT", tt.curlExit)
			if err := os.WriteFile(fixture, []byte(tt.script), 0600); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"-fsSL"}, tt.options...)
			args = append(args, source)
			var stdout, stderr bytes.Buffer
			if got := run(args, &stdout, &stderr, denyProceed); got != tt.code {
				t.Fatalf("exit = %d, want %d, stderr = %q", got, tt.code, stderr.String())
			}
			if tt.code == 0 && stdout.String() != tt.script {
				t.Errorf("stdout differs from downloaded bytes")
			}
			if tt.code != 0 && stdout.Len() != 0 {
				t.Errorf("stdout leaked %d bytes on failure", stdout.Len())
			}
			if tt.stderr == "" && stderr.Len() != 0 || !strings.Contains(stderr.String(), tt.stderr) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.stderr)
			}
			raw, err := os.ReadFile(captured)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"--disable", "--fail", "--silent", "--show-error", "--location", "--max-redirs", "5",
				"--proto", "=https", "--proto-redir", "=https", "--globoff", "--max-filesize",
				fmt.Sprint(maxScriptBytes), "--", source}
			if got := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"); !reflect.DeepEqual(got, want) {
				t.Errorf("curl args = %q, want %q", got, want)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestRunOutputError(t *testing.T) {
	fixture, _ := fakeCurl(t)
	if err := os.WriteFile(fixture, []byte("echo ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if got := run([]string{"https://example.com"}, failingWriter{}, &stderr, denyProceed); got != 1 || !strings.Contains(stderr.String(), "write failed") {
		t.Errorf("exit = %d, stderr = %q; want exit 1 and write failure", got, stderr.String())
	}
}

func TestRunMissingCurl(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var stdout, stderr bytes.Buffer
	if got := run([]string{"https://example.com"}, &stdout, &stderr, denyProceed); got != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "download failed") {
		t.Errorf("exit = %d, stdout = %q, stderr = %q; want download failure without stdout", got, stdout.String(), stderr.String())
	}
}

func denyProceed() bool { return false }

func TestAskToProceed(t *testing.T) {
	for _, tt := range []struct {
		input string
		want  bool
	}{
		{"y\n", true}, {" YES \r\n", true}, {"n\n", false},
		{"\n", false}, {"", false}, {"yes", false}, {"yes please\n", false},
		{strings.Repeat(" ", 64) + "y\n", false},
	} {
		var prompt bytes.Buffer
		if got := askToProceed(strings.NewReader(tt.input), &prompt); got != tt.want {
			t.Errorf("askToProceed(%q) = %t, want %t", tt.input, got, tt.want)
		}
		if !strings.Contains(prompt.String(), "[y/N]") {
			t.Errorf("missing default in prompt: %q", prompt.String())
		}
	}
	if askToProceed(strings.NewReader("yes\n"), failingWriter{}) {
		t.Error("approval accepted without a visible prompt")
	}
}

func TestRunConfirmation(t *testing.T) {
	tests := []struct {
		name, script        string
		approve             bool
		wantCalls, wantCode int
	}{
		{"approve all findings", "rm file\neval something\n", true, 1, 0},
		{"decline", "rm file\n", false, 1, 1},
		{"clean script", "echo ok\n", false, 0, 0},
		{"parse failure stays blocked", "if true; then\n", true, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture, _ := fakeCurl(t)
			if err := os.WriteFile(fixture, []byte(tt.script), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			calls := 0
			confirm := func() bool {
				calls++
				if stdout.Len() != 0 || !strings.Contains(stderr.String(), "[file-deletion]") {
					t.Error("confirmation must follow findings and precede any script output")
				}
				if strings.Contains(tt.script, "eval") && !strings.Contains(stderr.String(), "[eval]") {
					t.Error("all findings should be shown before confirmation")
				}
				return tt.approve
			}
			code := run([]string{"https://example.com"}, &stdout, &stderr, confirm)
			if code != tt.wantCode || calls != tt.wantCalls {
				t.Fatalf("exit = %d, prompts = %d, want %d and %d", code, calls, tt.wantCode, tt.wantCalls)
			}
			want := ""
			if tt.wantCode == 0 {
				want = tt.script
			}
			if stdout.String() != want {
				t.Errorf("stdout = %q, want %q", stdout.String(), want)
			}
		})
	}
}

func TestRunDryRun(t *testing.T) {
	tests := []struct {
		name, script, curlExit, message string
		code                            int
	}{
		{"pass", "#!/usr/bin/env bash\na=(b)\n", "0", "dry run passed", 0},
		{"finding", "rm file\n", "0", "dry run failed", 1},
		{"parse failure", "if true; then\n", "0", "could not parse", 1},
		{"download failure", "echo ok\n", "18", "download failed", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture, _ := fakeCurl(t)
			t.Setenv("SCAN_TEST_EXIT", tt.curlExit)
			if err := os.WriteFile(fixture, []byte(tt.script), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			code := run([]string{"--dry-run", "-fsSL", "https://example.com/install"}, &stdout, &stderr, func() bool {
				t.Fatal("dry run requested confirmation")
				return false
			})
			if code != tt.code || stdout.Len() != 0 || !strings.Contains(stderr.String(), tt.message) {
				t.Errorf("exit = %d, stdout = %q, stderr = %q; want exit %d, empty stdout, stderr containing %q",
					code, stdout.String(), stderr.String(), tt.code, tt.message)
			}
		})
	}
}
