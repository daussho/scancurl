# scancurl

A static scanner for shell installers. Building the CLI requires Go 1.23 or
later. Downloading scripts requires `curl` on your PATH.

## Installation

```bash
go install github.com/daussho/scancurl@latest
```

Make sure Go's binary directory is on your PATH. Go installs the command
in `GOBIN` when set, or in the `bin` directory under `GOPATH` otherwise.

To build from a checkout, run `go build .` and use `./scancurl`.

## Usage

Scan a local file without downloading, printing, or running it:

```bash
scancurl scan ./install.sh
```

Local scan mode prints findings and a summary on stderr. It exits with status
0 when the scan passes, 1 for blocking findings or scan errors, and 2 for
invalid usage. To override the shell detected from the shebang, run
`scancurl scan -shell bash ./install.sh`.

Scan a URL without printing or running the script:

```fish
scancurl --dry-run -fsSL https://example.com/install.sh
```

Dry-run mode reports the result on stderr and leaves stdout empty. It exits
with status 0 if the scan passes and 1 if a finding blocks the script or
the scan fails.

To pipe the script to a shell, run this from Bash:

```bash
set -o pipefail
scancurl -f https://example.com/install.sh | sh
```

For a script that requires Bash:

```bash
scancurl -fsSL https://example.com/install.sh | bash
```

The parser detects `sh` or `bash` from the shebang by default, including forms
such as `#!/usr/bin/env bash`. Scripts without a shebang use the POSIX `sh`
parser. Use `-shell bash` or `-shell sh` to select the parser manually. The
command after the pipe determines which shell runs the script.

The CLI accepts one HTTPS URL. You can combine `-f`, `-s`, `-S`, and `-L`
as `-fsSL`. All four behaviors are enabled by default, with redirects limited
to HTTPS.

The scanner flags literal `eval` calls, direct pipelines from `curl` or
`wget` to a shell, and direct calls to `rm`, `unlink`, `rmdir`, and
`find -delete`. A static heuristic allows `rm` with a single target of the
form `-- "$variable"` when the value comes directly from `mktemp` in the same
statement list. Reassignments, additional targets, and expansions such as
`"$variable/.."` still trigger a finding.

The scanner also tracks `curl -o` and `curl --output` followed by execution
of the same path, directly or through a shell. It follows simple literal paths
and quoted variables in the same statement list, and reports the lines of
both the download and the execution. If `tar` or `unzip` extracts a tracked
archive and a later command runs a path under the extraction directory, the
finding reports all three lines. This rule compares paths in the script and
does not inspect the archive to verify which files it contains.

The deletion rule also recognizes cleanup after guarded download and extraction.
It can allow removal of the exact archive or a matching staging folder when
the script moves a file from that folder into its final installation path.
Every target in the cleanup call must match the tracked artifacts. This
heuristic infers paths from the script and cannot tell whether an artifact
already existed on disk.

Progress and findings appear on stderr. `[~]` marks a stage in progress,
`[v]` marks a completed stage, and `[x]` marks an error or a blocking
finding. On a terminal these markers appear in yellow, green, and red,
respectively. Redirecting stderr produces plain text. Findings include line numbers.

In regular mode, findings trigger a confirmation prompt on the terminal.
Enter `y` or `yes` to proceed. Pressing Enter, giving any other answer, or
running without a terminal declines execution. A declined script, failed
download, or parse error returns status 1 with empty stdout. Status 2
indicates incorrect usage. Scripts that pass or receive approval are emitted
byte for byte.

These rules cover a limited set of patterns and can flag legitimate installers.
A script that passes can still perform harmful actions through commands
constructed at runtime or files downloaded later.

## Tests

Run `go test -cover ./...`. The CLI tests use a local stand-in for `curl` to
simulate downloads. They run offline without executing installer scripts.
