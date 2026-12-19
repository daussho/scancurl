package main

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	tempVariable = regexp.MustCompile("^[a-z_][a-z0-9_]*$")
	cleanupTrap  = regexp.MustCompile(`^rm -rf -- "\$[a-z_][a-z0-9_]*"$`)
	tempTemplate = regexp.MustCompile(`^/[a-zA-Z0-9._/-]*XXX+$`)
)

// temporaryCleanups recognizes a single, quoted mktemp target in a straight-line
// statement list. Other assignments or shell constructs that can change the
// variable or working directory invalidate the exception.
func temporaryCleanups(tree *syntax.File) map[*syntax.CallExpr]bool {
	writes := make(map[string][]syntax.Pos)
	lists := [][]*syntax.Stmt{tree.Stmts}
	unsafe := false
	syntax.Walk(tree, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.Assign:
			if node.Name != nil {
				writes[node.Name.Value] = append(writes[node.Name.Value], node.Pos())
			}
		case *syntax.WordIter:
			writes[node.Name.Value] = append(writes[node.Name.Value], node.Pos())
		case *syntax.ParamExp:
			if node.Exp != nil && (node.Exp.Op == syntax.AssignUnset || node.Exp.Op == syntax.AssignUnsetOrNull) {
				writes[node.Param.Value] = append(writes[node.Param.Value], node.Pos())
			}
		case *syntax.ArithmCmd:
			recordArithmeticNames(node.X, writes)
		case *syntax.ArithmExp:
			recordArithmeticNames(node.X, writes)
		case *syntax.CStyleLoop:
			for _, expr := range []syntax.ArithmExpr{node.Init, node.Cond, node.Post} {
				recordArithmeticNames(expr, writes)
			}
		case *syntax.DeclClause:
			// Declaration flags can create namerefs or otherwise change assignments.
			if node.Variant.Value != "local" && node.Variant.Value != "export" && node.Variant.Value != "readonly" {
				unsafe = true
			}
			for _, arg := range node.Args {
				if arg.Name == nil {
					unsafe = true
				}
			}
		case *syntax.FuncDecl:
			switch node.Name.Value {
			case "mktemp", "rm", "trap":
				unsafe = true
			}
			if block, ok := node.Body.Cmd.(*syntax.Block); ok {
				lists = append(lists, block.Stmts)
			}
		case *syntax.CallExpr:
			if len(node.Args) > 0 {
				cleanup := cleanupTarget(node)
				for _, arg := range node.Args[1:] {
					if name := quotedParameter(arg); name != "" && name != cleanup {
						writes[name] = append(writes[name], arg.Pos())
					}
				}
			}
			switch commandName(node) {
			case "eval", ".", "source", "read", "readarray", "mapfile", "unset", "getopts", "let", "alias", "enable", "builtin":
				unsafe = true
			case "command":
				unsafe = unsafe || len(node.Args) < 2 || (literalWord(node.Args[1]) != "-v" && literalWord(node.Args[1]) != "-V")
			case "printf":
				for _, arg := range node.Args[1:] {
					if strings.HasPrefix(literalWord(arg), "-v") {
						unsafe = true
					}
				}
			case "trap":
				unsafe = unsafe || len(node.Args) != 3 || literalWord(node.Args[2]) != "EXIT" ||
					(literalWord(node.Args[1]) != "-" && !cleanupTrap.MatchString(literalWord(node.Args[1])))
			}
		}
		return !unsafe
	})
	if unsafe || changesDirectory(tree) {
		return nil
	}

	cleanups := make(map[*syntax.CallExpr]bool)
	for _, list := range lists {
		declared := make(map[string]syntax.Pos)
		created := make(map[string]bool)
		for _, stmt := range list {
			if len(created) != 0 && hasDynamicCommand(stmt) {
				clear(created)
			}
			if stmt.Background || stmt.Negated || stmt.Coprocess || len(stmt.Redirs) != 0 {
				continue
			}
			switch cmd := stmt.Cmd.(type) {
			case *syntax.DeclClause:
				if cmd.Variant.Value == "local" {
					for _, arg := range cmd.Args {
						if arg.Name != nil && arg.Naked {
							declared[arg.Name.Value] = arg.Pos()
						}
					}
				}
			case *syntax.CallExpr:
				if len(cmd.Args) == 0 && len(cmd.Assigns) == 1 {
					assign := cmd.Assigns[0]
					name := assign.Name.Value
					if isMktempAssignment(assign) && uniqueTempWrite(writes[name], assign.Pos(), declared[name]) {
						created[name] = true
					}
				}
				if name := cleanupTarget(cmd); created[name] {
					cleanups[cmd] = true
					delete(created, name)
				}
			}
		}
	}
	return cleanups
}

func hasDynamicCommand(stmt *syntax.Stmt) bool {
	found := false
	syntax.Walk(stmt, func(node syntax.Node) bool {
		if call, ok := node.(*syntax.CallExpr); ok && len(call.Args) != 0 && commandName(call) == "" {
			found = true
		}
		return !found
	})
	return found
}

func recordArithmeticNames(expr syntax.ArithmExpr, writes map[string][]syntax.Pos) {
	if expr == nil {
		return
	}
	syntax.Walk(expr, func(node syntax.Node) bool {
		if lit, ok := node.(*syntax.Lit); ok && tempVariable.MatchString(lit.Value) {
			writes[lit.Value] = append(writes[lit.Value], lit.Pos())
		}
		return true
	})
}

func uniqueTempWrite(positions []syntax.Pos, assignment, declaration syntax.Pos) bool {
	for _, pos := range positions {
		if pos != assignment && pos != declaration {
			return false
		}
	}
	return true
}

func changesDirectory(tree *syntax.File) bool {
	changed := false
	syntax.Walk(tree, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.Subshell, *syntax.CmdSubst:
			return false
		case *syntax.CallExpr:
			switch commandName(node) {
			case "cd", "pushd", "popd":
				changed = true
			}
		}
		return !changed
	})
	return changed
}

func isMktempAssignment(assign *syntax.Assign) bool {
	if assign.Append || assign.Index != nil || !tempVariable.MatchString(assign.Name.Value) || assign.Value == nil {
		return false
	}
	parts := assign.Value.Parts
	if len(parts) == 1 {
		if quoted, ok := parts[0].(*syntax.DblQuoted); ok && !quoted.Dollar {
			parts = quoted.Parts
		}
	}
	if len(parts) != 1 {
		return false
	}
	sub, ok := parts[0].(*syntax.CmdSubst)
	if !ok || sub.TempFile || sub.ReplyVar || len(sub.Stmts) != 1 {
		return false
	}
	stmt := sub.Stmts[0]
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || stmt.Negated || stmt.Background || stmt.Coprocess || len(stmt.Redirs) != 0 ||
		len(call.Assigns) != 0 || commandName(call) != "mktemp" {
		return false
	}
	args := call.Args[1:]
	if len(args) > 0 && literalWord(args[0]) == "-d" {
		args = args[1:]
	}
	if len(args) == 0 {
		return true
	}
	if len(args) == 2 && literalWord(args[0]) == "--" {
		args = args[1:]
	}
	return len(args) == 1 && mktempTemplate(args[0])
}

func mktempTemplate(word *syntax.Word) bool {
	if tempTemplate.MatchString(literalWord(word)) {
		return true
	}
	if len(word.Parts) != 1 {
		return false
	}
	quoted, ok := word.Parts[0].(*syntax.DblQuoted)
	if !ok || quoted.Dollar || len(quoted.Parts) != 2 || plainParameter(quoted.Parts[0]) == "" {
		return false
	}
	suffix, ok := quoted.Parts[1].(*syntax.Lit)
	return ok && tempTemplate.MatchString(suffix.Value) && !strings.Contains(strings.TrimPrefix(suffix.Value, "/"), "/")
}

func cleanupTarget(cmd *syntax.CallExpr) string {
	if commandName(cmd) != "rm" || len(cmd.Assigns) != 0 || len(cmd.Args) < 3 {
		return ""
	}
	separator := len(cmd.Args) - 2
	if literalWord(cmd.Args[separator]) != "--" {
		return ""
	}
	for _, option := range cmd.Args[1:separator] {
		switch literalWord(option) {
		case "-r", "-R", "-f", "-rf", "-fr", "-Rf", "-fR":
		default:
			return ""
		}
	}
	return quotedParameter(cmd.Args[separator+1])
}

func quotedParameter(word *syntax.Word) string {
	parts := word.Parts
	if len(parts) == 1 {
		if quoted, ok := parts[0].(*syntax.DblQuoted); ok && !quoted.Dollar && len(quoted.Parts) == 1 {
			return plainParameter(quoted.Parts[0])
		}
	}
	return ""
}

func plainParameter(part syntax.WordPart) string {
	param, ok := part.(*syntax.ParamExp)
	if !ok || param.Excl || param.Length || param.Width || param.Index != nil || param.Slice != nil ||
		param.Repl != nil || param.Names != 0 || param.Exp != nil {
		return ""
	}
	return param.Param.Value
}
