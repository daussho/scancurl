package main

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

type downloadTrace struct {
	downloads   map[string]uint
	extractions map[string]executionSource
}

func (trace downloadTrace) clear() {
	clear(trace.downloads)
	clear(trace.extractions)
}

func (trace downloadTrace) source(target string) executionSource {
	if line := trace.downloads[target]; line != 0 {
		return executionSource{downloadLine: line}
	}
	return extractedSource(target, trace.extractions)
}

// downloadedExecutions matches paths within straight-line code.
// Each block starts with fresh state, and unmodeled statements clear that state.
func downloadedExecutions(tree *syntax.File) map[*syntax.CallExpr]executionSource {
	executions := make(map[*syntax.CallExpr]executionSource)
	syntax.Walk(tree, func(node syntax.Node) bool {
		var stmts []*syntax.Stmt
		switch node := node.(type) {
		case *syntax.File:
			stmts = node.Stmts
		case *syntax.Block:
			stmts = node.Stmts
		case *syntax.Subshell:
			stmts = node.Stmts
		}
		if len(stmts) != 0 {
			trace := downloadTrace{make(map[string]uint), make(map[string]executionSource)}
			for _, stmt := range stmts {
				trackDownload(stmt, trace, executions)
				if _, conditional := stmt.Cmd.(*syntax.BinaryCmd); conditional {
					// A chain does not establish a download for later statements.
					trace.clear()
				}
			}
		}
		return true
	})
	return executions
}

func trackDownload(stmt *syntax.Stmt, trace downloadTrace, executions map[*syntax.CallExpr]executionSource) {
	if stmt.Background || stmt.Negated || stmt.Coprocess || len(stmt.Redirs) != 0 {
		trace.clear()
		return
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.BinaryCmd:
		if cmd.Op == syntax.AndStmt {
			trackDownload(cmd.X, trace, executions)
			trackDownload(cmd.Y, trace, executions)
		} else {
			trace.clear()
		}
	case *syntax.CallExpr:
		if len(cmd.Assigns) != 0 || len(cmd.Args) == 0 {
			trace.clear()
			return
		}
		if source := trace.source(executedPath(cmd)); source.downloadLine != 0 {
			executions[cmd] = source
		}
		switch commandName(cmd) {
		case "curl":
			if output := curlOutputPath(cmd.Args[1:]); output != "" {
				trace.downloads[output] = cmd.Pos().Line()
			} else {
				trace.clear()
			}
		case "tar", "unzip":
			archive, directory := archiveExtraction(cmd.Args[1:], commandName(cmd) == "tar")
			if line := trace.downloads[archive]; line != 0 && !hasParentComponent(directory) {
				trace.extractions[directory] = executionSource{line, cmd.Pos().Line()}
			} else {
				trace.clear()
			}
		case "chmod", "mkdir", "echo", "true", ":":
			// These common intervening commands leave the tracked path in place.
			// Only preserve state when their arguments have no shell side effects.
			for _, arg := range cmd.Args[1:] {
				if simplePath(arg) == "" {
					trace.clear()
					break
				}
			}
		default:
			trace.clear()
		}
	default:
		trace.clear()
	}
}

func curlOutputPath(args []*syntax.Word) string {
	var output string
	for i := 0; i < len(args); i++ {
		option := literalWord(args[i])
		if option == "--" {
			break
		}
		if option == "" {
			if attached := attachedOutputPath(args[i]); attached != "" {
				if output != "" || strings.HasPrefix(attached, "-") {
					return ""
				}
				output = attached
			} else if simplePath(args[i]) == "" {
				return ""
			}
			continue
		}
		if !strings.HasPrefix(option, "-") {
			continue
		}
		switch option {
		case "--output", "-o":
			if output != "" || i+1 == len(args) {
				return ""
			}
			i++
			output = simplePath(args[i])
		case "--fail", "--fail-with-body", "--silent", "--show-error", "--location",
			"--location-trusted", "--progress-bar", "--compressed", "--retry-all-errors":
			continue
		case "--header", "--user-agent", "--retry", "--retry-delay", "--connect-timeout", "--max-time":
			if i+1 == len(args) {
				return ""
			}
			i++
		default:
			switch {
			case strings.HasPrefix(option, "--output="):
				if output != "" {
					return ""
				}
				output = normalizedPath(strings.TrimPrefix(option, "--output="))
			case strings.HasPrefix(option, "--"):
				return ""
			default:
				short := option[1:]
				flags, value, hasOutput := strings.Cut(short, "o")
				if strings.Trim(flags, "fsSLq#") != "" {
					return ""
				}
				if !hasOutput {
					continue
				}
				if output != "" {
					return ""
				}
				if value != "" {
					output = normalizedPath(value)
				} else {
					if i+1 == len(args) {
						return ""
					}
					i++
					output = simplePath(args[i])
				}
			}
		}
		if strings.HasPrefix(output, "-") {
			return ""
		}
	}
	return output
}

// attachedOutputPath handles a quoted expansion in --output="$file" or -o"$file".
func attachedOutputPath(word *syntax.Word) string {
	if len(word.Parts) < 2 {
		return ""
	}
	prefix, ok := word.Parts[0].(*syntax.Lit)
	if !ok {
		return ""
	}
	if prefix.Value != "--output=" {
		short := strings.TrimPrefix(prefix.Value, "-")
		flags, tail, found := strings.Cut(short, "o")
		if short == prefix.Value || !found || tail != "" || strings.Trim(flags, "fsSLq#") != "" {
			return ""
		}
	}
	return simplePath(&syntax.Word{Parts: word.Parts[1:]})
}

func executedPath(cmd *syntax.CallExpr) string {
	switch commandName(cmd) {
	case "sh", "bash", "dash", "zsh", "ksh":
		for i, arg := range cmd.Args[1:] {
			option := literalWord(arg)
			switch {
			case option == "--":
				if i+2 < len(cmd.Args) {
					return simplePath(cmd.Args[i+2])
				}
				return ""
			case strings.HasPrefix(option, "-"):
				if len(option) < 2 || strings.Trim(option[1:], "euxv") != "" {
					return ""
				}
			default:
				return simplePath(arg)
			}
		}
		return ""
	default:
		target := simplePath(cmd.Args[0])
		// A bare literal runs through PATH. A variable may hold a full path.
		if !strings.Contains(literalWord(cmd.Args[0]), "/") &&
			!strings.Contains(target, "/") && !strings.ContainsRune(target, 0) {
			return ""
		}
		return target
	}
}

func simplePath(word *syntax.Word) string {
	var value strings.Builder
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(part.Value, "\\*?[]~{}\x00") {
				return ""
			}
			value.WriteString(part.Value)
		case *syntax.SglQuoted:
			if part.Dollar || strings.ContainsRune(part.Value, 0) {
				return ""
			}
			value.WriteString(part.Value)
		case *syntax.DblQuoted:
			if part.Dollar {
				return ""
			}
			for _, item := range part.Parts {
				if lit, ok := item.(*syntax.Lit); ok && !strings.ContainsAny(lit.Value, "\\\x00") {
					value.WriteString(lit.Value)
				} else if name := plainParameter(item); name != "" {
					value.WriteByte(0)
					value.WriteString(name)
					value.WriteByte(0)
				} else {
					return ""
				}
			}
		default:
			return ""
		}
	}
	return normalizedPath(value.String())
}

func normalizedPath(value string) string {
	if !strings.ContainsRune(value, 0) {
		return strings.TrimPrefix(value, "./")
	}
	return value
}
