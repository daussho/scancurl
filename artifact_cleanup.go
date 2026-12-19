package main

import (
	"path"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

type artifactCleanup struct {
	archive, directory, staging string
}

var archiveSuffixes = []string{".zip", ".tar", ".tar.gz", ".tgz", ".tar.xz", ".txz", ".tar.bz2", ".tbz2", ".tar.zst"}

// artifactCleanups recognizes guarded download and extraction sequences with
// matching cleanup operands. It infers path provenance, not filesystem ownership.
func artifactCleanups(tree *syntax.File) map[*syntax.CallExpr]bool {
	handlers := make(map[string]syntax.Pos)
	fragmentWrites := make(map[string][]*syntax.Assign)
	arithmeticWrites := make(map[string][]syntax.Pos)
	var lists [][]*syntax.Stmt
	unsafe := false
	syntax.Walk(tree, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.File:
			lists = append(lists, node.Stmts)
		case *syntax.Block:
			lists = append(lists, node.Stmts)
		case *syntax.Assign:
			if node.Name != nil && !node.Naked {
				fragmentWrites[node.Name.Value] = append(fragmentWrites[node.Name.Value], node)
			}
		case *syntax.FuncDecl:
			switch node.Name.Value {
			case "curl", "tar", "unzip", "mv", "chmod", "rm", "exit", "return":
				unsafe = true
			}
			_, alreadyDefined := handlers[node.Name.Value]
			block, defaultBody := node.Body.Cmd.(*syntax.Block)
			handlers[node.Name.Value] = syntax.Pos{}
			if !alreadyDefined && defaultBody && simpleFailureHandler(block) {
				handlers[node.Name.Value] = node.Pos()
			}
		case *syntax.CallExpr:
			switch commandName(node) {
			case "source", ".", "eval", "read", "readarray", "mapfile", "getopts", "unset",
				"let", "alias", "enable", "builtin", "trap":
				unsafe = true
			case "command":
				if len(node.Args) < 2 || (literalWord(node.Args[1]) != "-v" && literalWord(node.Args[1]) != "-V") {
					unsafe = true
				}
			case "printf":
				if len(node.Args) > 1 && strings.HasPrefix(literalWord(node.Args[1]), "-v") {
					unsafe = true
				}
			}
		case *syntax.DeclClause:
			for _, arg := range node.Args {
				if arg.Name == nil {
					unsafe = true
				}
			}
		case *syntax.ArithmCmd:
			recordArithmeticNames(node.X, arithmeticWrites)
		case *syntax.ArithmExp:
			recordArithmeticNames(node.X, arithmeticWrites)
		case *syntax.CStyleLoop:
			for _, expr := range []syntax.ArithmExpr{node.Init, node.Cond, node.Post} {
				recordArithmeticNames(expr, arithmeticWrites)
			}
		case *syntax.WordIter:
			fragmentWrites[node.Name.Value] = append(fragmentWrites[node.Name.Value], nil)
		case *syntax.ParamExp:
			if node.Exp != nil && (node.Exp.Op == syntax.AssignUnset || node.Exp.Op == syntax.AssignUnsetOrNull) {
				fragmentWrites[node.Param.Value] = append(fragmentWrites[node.Param.Value], nil)
			}
		}
		return !unsafe
	})
	if unsafe {
		return nil
	}
	for name := range arithmeticWrites {
		fragmentWrites[name] = append(fragmentWrites[name], nil)
	}

	cleanups := make(map[*syntax.CallExpr]bool)
	for _, stmts := range lists {
		aliases := make(map[string]string)
		var trace artifactCleanup
		for _, stmt := range stmts {
			call, guarded := artifactCall(stmt, handlers)
			if call == nil || len(call.Args) == 0 {
				trace = artifactCleanup{}
				if call != nil && len(call.Assigns) == 1 && call.Assigns[0].Name != nil {
					assign := call.Assigns[0]
					name := assign.Name.Value
					if len(fragmentWrites[name]) == 1 {
						aliases[name] = assignmentPath(assign)
					}
				}
				continue
			}
			switch name := literalWord(call.Args[0]); name {
			case "curl":
				trace = artifactCleanup{}
				if guarded {
					trace.archive = curlOutputPath(call.Args[1:])
				}
			case "tar", "unzip":
				archive, dir := archiveExtraction(call.Args[1:], name == "tar")
				if guarded && trace.archive != "" && archive == trace.archive && dir != "." && dir != "/" && !hasParentComponent(dir) {
					trace.directory = dir
					trace.staging = ""
				} else {
					trace = artifactCleanup{}
				}
			case "mv":
				trace.staging = ""
				if guarded && trace.directory != "" {
					trace.staging = movedStagingDirectory(call.Args[1:], trace, aliases, fragmentWrites)
				}
				if trace.staging == "" {
					trace = artifactCleanup{}
				}
			case "chmod":
				for _, arg := range call.Args[1:] {
					if simplePath(arg) == "" {
						trace = artifactCleanup{}
						break
					}
				}
			case "rm":
				if artifactRemoval(call.Args[1:], trace, aliases) {
					cleanups[call] = true
				}
				trace = artifactCleanup{}
			default:
				trace = artifactCleanup{}
			}
		}
	}
	return cleanups
}

func plainCall(stmt *syntax.Stmt) *syntax.CallExpr {
	if stmt.Negated || stmt.Background || stmt.Coprocess || len(stmt.Redirs) != 0 {
		return nil
	}
	call, _ := stmt.Cmd.(*syntax.CallExpr)
	return call
}

func artifactCall(stmt *syntax.Stmt, handlers map[string]syntax.Pos) (*syntax.CallExpr, bool) {
	if call := plainCall(stmt); call != nil {
		if len(call.Args) == 0 || len(call.Assigns) == 0 {
			return call, false
		}
		return nil, false
	}
	chain, ok := stmt.Cmd.(*syntax.BinaryCmd)
	if !ok || chain.Op != syntax.OrStmt || stmt.Negated || stmt.Background || stmt.Coprocess || len(stmt.Redirs) != 0 {
		return nil, false
	}
	left, right := plainCall(chain.X), plainCall(chain.Y)
	if left == nil || right == nil || len(left.Assigns) != 0 || len(right.Assigns) != 0 {
		return nil, false
	}
	if exitsWithFailure(right) {
		return left, true
	}
	if len(right.Args) > 0 {
		handler := handlers[literalWord(right.Args[0])]
		if handler.IsValid() && handler.Offset() < stmt.Pos().Offset() {
			return left, true
		}
	}
	return nil, false
}

func simpleFailureHandler(block *syntax.Block) bool {
	if len(block.Stmts) == 0 || !exitsWithFailure(plainCall(block.Stmts[len(block.Stmts)-1])) {
		return false
	}
	for _, stmt := range block.Stmts[:len(block.Stmts)-1] {
		call, ok := stmt.Cmd.(*syntax.CallExpr)
		if !ok || len(call.Assigns) != 0 || commandName(call) != "echo" {
			return false
		}
	}
	return true
}

func exitsWithFailure(call *syntax.CallExpr) bool {
	return call != nil && len(call.Assigns) == 0 && len(call.Args) == 2 &&
		literalWord(call.Args[0]) == "exit" && literalWord(call.Args[1]) == "1"
}

func assignmentPath(assign *syntax.Assign) string {
	if assign == nil || assign.Value == nil || assign.Append || assign.Index != nil {
		return ""
	}
	value := simplePath(assign.Value)
	if value != "" {
		return value
	}
	// Shell assignment values do not undergo word splitting or globbing.
	return simplePath(&syntax.Word{Parts: []syntax.WordPart{&syntax.DblQuoted{Parts: assign.Value.Parts}}})
}

func resolveArtifactAlias(name string, aliases map[string]string) string {
	if rest, ok := strings.CutPrefix(name, "\x00"); ok {
		variable, tail, end := strings.Cut(rest, "\x00")
		if value := aliases[variable]; end && value != "" {
			return value + tail
		}
	}
	return name
}

func movedStagingDirectory(args []*syntax.Word, trace artifactCleanup, aliases map[string]string, writes map[string][]*syntax.Assign) string {
	if len(args) != 2 {
		return ""
	}
	source := simplePath(args[0])
	dest := resolveArtifactAlias(simplePath(args[1]), aliases)
	archive := resolveArtifactAlias(trace.archive, aliases)
	member, underDirectory := strings.CutPrefix(source, trace.directory+"/")
	folder, file, hasFile := strings.Cut(member, "/")
	base := path.Base(dest)
	suffix, matchingName := strings.CutPrefix(folder, base+"-")
	ext, matchingArchive := strings.CutPrefix(archive, dest)
	if !underDirectory || !hasFile || file == "" || !matchingName || !matchingArchive ||
		path.Dir(dest) != trace.directory || !literalFragment(base) || !safeNameSuffix(suffix, writes) ||
		hasParentComponent(source) || hasParentComponent(dest) || !isArchiveSuffix(ext) {
		return ""
	}
	return trace.directory + "/" + folder
}

func literalFragment(value string) bool {
	return value != "" && strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") == ""
}

func safeNameSuffix(suffix string, writes map[string][]*syntax.Assign) bool {
	parts := strings.Split(suffix, "\x00")
	if suffix == "" || len(parts)%2 != 1 {
		return false
	}
	for i, part := range parts {
		if i%2 == 0 {
			if part != "" && !literalFragment(part) {
				return false
			}
			continue
		}
		literalAssignment := false
		for _, write := range writes[part] {
			value := assignmentPath(write)
			if literalFragment(value) {
				literalAssignment = true
			} else if tail, ok := strings.CutPrefix(value, "\x00"+part+"\x00"); !ok || !literalFragment(tail) {
				return false
			}
		}
		if !literalAssignment {
			return false
		}
	}
	return true
}

func isArchiveSuffix(value string) bool {
	for _, suffix := range archiveSuffixes {
		if value == suffix {
			return true
		}
	}
	return false
}

func artifactRemoval(args []*syntax.Word, trace artifactCleanup, aliases map[string]string) bool {
	if trace.directory == "" {
		return false
	}
	archive := resolveArtifactAlias(trace.archive, aliases)
	if path.Dir(archive) != trace.directory || hasParentComponent(archive) {
		return false
	}
	file := path.Base(archive)
	archiveFile := false
	for _, suffix := range archiveSuffixes {
		if stem, found := strings.CutSuffix(file, suffix); found && literalFragment(stem) {
			archiveFile = true
			break
		}
	}
	if !archiveFile {
		return false
	}
	recursive := false
	for len(args) > 0 {
		switch literalWord(args[0]) {
		case "-f":
		case "-r", "-R", "-rf", "-fr", "-Rf", "-fR":
			recursive = true
		case "--":
			args = args[1:]
			goto targets
		default:
			goto targets
		}
		args = args[1:]
	}

targets:
	seenArchive, seenStaging := false, false
	for _, arg := range args {
		target := simplePath(arg)
		switch {
		case target == trace.archive && !seenArchive:
			seenArchive = true
		case trace.staging != "" && target == trace.staging && !seenStaging:
			seenStaging = true
		default:
			return false
		}
	}
	return len(args) > 0 && (!recursive || seenStaging)
}
