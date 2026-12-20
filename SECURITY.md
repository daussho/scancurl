# Security policy

## Supported versions

Security fixes target the latest release. Check whether the issue affects the
[latest release](https://github.com/daussho/scancurl/releases/latest) before
reporting it.

## Report a vulnerability

Use [GitHub's private reporting form](https://github.com/daussho/scancurl/security/advisories/new)
for security issues in scancurl itself. Keep vulnerability details in the
private report while we review them.

Include the affected version or commit, your operating system, the command
you ran, and the observed and expected behavior. A minimal, sanitized script
that reproduces the issue is helpful. For scanner behavior, use
`scancurl scan ./example.sh` so the example can be reviewed without running it.

For a false positive or a detection gap within the scanner's documented limits,
use [GitHub Issues](https://github.com/daussho/scancurl/issues) with a sanitized
example. A passing scan means the static rules found no blocking patterns.
