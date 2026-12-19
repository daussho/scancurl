package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"mvdan.cc/sh/v3/syntax"
)

const maxScriptBytes = 2 << 20

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, confirmOnTerminal))
}

func run(args []string, stdout, stderr io.Writer, confirm func() bool) int {
	flags := flag.NewFlagSet("scancurl", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Bool("f", true, "fail on HTTP errors (always enabled)")
	flags.Bool("s", true, "suppress progress output (always enabled)")
	flags.Bool("S", true, "show curl errors (always enabled)")
	flags.Bool("L", true, "follow HTTPS redirects (always enabled)")
	dryRun := flags.Bool("dry-run", false, "scan without emitting the script")
	shell := flags.String("shell", "auto", "script dialect: auto, sh, or bash")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: scancurl [--dry-run] [-fsSL] [-shell auto|sh|bash] https://example.com/install.sh")
	}
	if err := flags.Parse(expandCurlFlags(args)); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 || (*shell != "auto" && *shell != "sh" && *shell != "bash") {
		flags.Usage()
		return 2
	}

	source, err := url.Parse(flags.Arg(0))
	if err != nil || source.Scheme != "https" || source.Hostname() == "" || source.User != nil {
		fmt.Fprintln(stderr, "scancurl: expected one HTTPS URL without embedded credentials")
		return 2
	}

	script, err := download(source.String(), stderr)
	if err != nil {
		fmt.Fprintf(stderr, "scancurl: download failed: %v\n", err)
		return 1
	}
	variant, err := scriptDialect(script, *shell)
	if err != nil {
		fmt.Fprintf(stderr, "scancurl: %v\n", err)
		return 1
	}
	findings, err := scan(script, variant)
	if err != nil {
		fmt.Fprintf(stderr, "scancurl: could not parse script: %q\n", err.Error())
		return 1
	}
	blocked := reportFindings(stderr, findings, isReviewedBunInstaller(source, script))
	if *dryRun {
		if blocked {
			fmt.Fprintln(stderr, "scancurl: dry run failed: blocking findings")
			return 1
		}
		fmt.Fprintln(stderr, "scancurl: dry run passed: no blocking findings")
		return 0
	}
	if blocked {
		if !confirm() {
			return 1
		}
		fmt.Fprintln(stderr, "scancurl: proceeding with user approval")
	}
	if _, err := stdout.Write(script); err != nil {
		fmt.Fprintf(stderr, "scancurl: write failed: %v\n", err)
		return 1
	}
	return 0
}

// reportFindings returns whether any finding blocks the script.
func reportFindings(stderr io.Writer, findings []finding, bunCleanup bool) bool {
	blocked := false
	for _, finding := range findings {
		if bunCleanup && finding.rule == "file-deletion" && finding.line == 161 {
			continue
		}
		fmt.Fprintf(stderr, "scancurl: finding at line %d [%s]: %s\n", finding.line, finding.rule, finding.message)
		blocked = true
	}
	return blocked
}

func confirmOnTerminal() bool {
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer terminal.Close()
	return askToProceed(terminal, terminal)
}

func askToProceed(input io.Reader, output io.Writer) bool {
	if _, err := fmt.Fprint(output, "scancurl: proceed despite the findings? [y/N] "); err != nil {
		return false
	}
	// Bound the input and require a complete line before accepting approval.
	answer, err := bufio.NewReader(io.LimitReader(input, 64)).ReadString('\n')
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true
	default:
		return false
	}
}

func isReviewedBunInstaller(source *url.URL, script []byte) bool {
	if source.String() != "https://bun.sh/install" {
		return false
	}
	// Line 161 removes the downloaded ZIP and its extracted directory.
	const reviewedSHA256 = "04882bf41679d49d9af108657a1e5515bf04fdf2940d12c0d0b1e5d79dc53be8"
	return fmt.Sprintf("%x", sha256.Sum256(script)) == reviewedSHA256
}

func scriptDialect(script []byte, shell string) (syntax.LangVariant, error) {
	if shell == "auto" {
		firstLine, _, _ := bytes.Cut(script, []byte("\n"))
		shebang, hasShebang := bytes.CutPrefix(firstLine, []byte("#!"))
		if !hasShebang {
			return syntax.LangPOSIX, nil
		}
		fields := strings.Fields(string(shebang))
		if len(fields) > 0 && path.Base(fields[0]) == "env" {
			fields = fields[1:]
			if len(fields) > 0 && (fields[0] == "-S" || fields[0] == "--split-string") {
				fields = fields[1:]
			}
		}
		if len(fields) == 0 {
			return 0, fmt.Errorf("shebang does not specify an interpreter")
		}
		shell = path.Base(fields[0])
	}
	switch shell {
	case "sh":
		return syntax.LangPOSIX, nil
	case "bash":
		return syntax.LangBash, nil
	default:
		return 0, fmt.Errorf("unsupported shebang interpreter %q", shell)
	}
}

// Split curl-style short option groups while preserving Go flags and their values.
func expandCurlFlags(args []string) []string {
	var expanded []string
	for i, arg := range args {
		if i > 0 && (args[i-1] == "-shell" || args[i-1] == "--shell") {
			expanded = append(expanded, arg)
			continue
		}
		if arg == "--" || arg == "-" || !strings.HasPrefix(arg, "-") {
			return append(expanded, args[i:]...)
		}
		group := strings.TrimPrefix(arg, "-")
		if len(group) < 2 || strings.Trim(group, "fsSL") != "" {
			expanded = append(expanded, arg)
			continue
		}
		for _, option := range group {
			expanded = append(expanded, "-"+string(option))
		}
	}
	return expanded
}

func download(source string, stderr io.Writer) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Disable curlrc and restrict both the initial request and redirects.
	curl := exec.CommandContext(ctx, "curl", "--disable", "--fail", "--silent", "--show-error",
		"--location", "--max-redirs", "5", "--proto", "=https", "--proto-redir", "=https",
		"--globoff", "--max-filesize", strconv.Itoa(maxScriptBytes), "--", source)
	curl.Stderr = stderr
	stream, err := curl.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := curl.Start(); err != nil {
		return nil, err
	}

	script, readErr := io.ReadAll(io.LimitReader(stream, maxScriptBytes+1))
	if readErr != nil || len(script) > maxScriptBytes {
		cancel()
	}
	waitErr := curl.Wait()
	switch {
	case readErr != nil:
		return nil, readErr
	case len(script) > maxScriptBytes:
		return nil, fmt.Errorf("script exceeds %d bytes", maxScriptBytes)
	case waitErr != nil && ctx.Err() != nil:
		return nil, ctx.Err()
	case waitErr != nil:
		return nil, waitErr
	case len(bytes.TrimSpace(script)) == 0:
		return nil, fmt.Errorf("empty response")
	default:
		return script, nil
	}
}
