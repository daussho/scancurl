package main

import (
	"bytes"
	"fmt"
	"path"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

type finding struct {
	line    uint
	rule    string
	message string
}

func scan(script []byte, dialect syntax.LangVariant) ([]finding, error) {
	tree, err := syntax.NewParser(syntax.Variant(dialect)).Parse(bytes.NewReader(script), "")
	if err != nil {
		return nil, err
	}
	cleanups := temporaryCleanups(tree)
	artifacts := artifactCleanups(tree)
	executions := downloadedExecutions(tree)
	var findings []finding
	syntax.Walk(tree, func(node syntax.Node) bool {
		switch cmd := node.(type) {
		case *syntax.BinaryCmd:
			if cmd.Op != syntax.Pipe && cmd.Op != syntax.PipeAll {
				break
			}
			left := pipelineEdge(cmd.X.Cmd, false)
			right := pipelineEdge(cmd.Y.Cmd, true)
			if (left == "curl" || left == "wget") && (right == "sh" || right == "bash" || right == "dash" || right == "zsh") {
				findings = append(findings, finding{cmd.OpPos.Line(), "download-to-shell", "passes a download directly to a shell"})
			}
		case *syntax.CallExpr:
			source := executions[cmd]
			switch {
			case source.extractLine != 0:
				findings = append(findings, finding{cmd.Pos().Line(), "download-extract-execute",
					fmt.Sprintf("executes a path under the directory used to extract an archive at line %d, downloaded by curl at line %d",
						source.extractLine, source.downloadLine)})
			case source.downloadLine != 0:
				findings = append(findings, finding{cmd.Pos().Line(), "download-then-execute",
					fmt.Sprintf("executes a file downloaded by curl at line %d", source.downloadLine)})
			}
			switch name := commandName(cmd); name {
			case "eval":
				findings = append(findings, finding{cmd.Pos().Line(), "eval", "eval executes arguments as shell code"})
			case "rm", "unlink", "rmdir":
				if cleanups[cmd] || artifacts[cmd] {
					break
				}
				findings = append(findings, finding{cmd.Pos().Line(), "file-deletion", "calls " + name + " to remove files or directories"})
			case "find":
				for _, arg := range cmd.Args[1:] {
					if literalWord(arg) == "-delete" {
						findings = append(findings, finding{arg.Pos().Line(), "file-deletion", "uses find -delete to remove matching files or directories"})
						break
					}
				}
			}
		}
		return true
	})
	return findings, nil
}

func pipelineEdge(cmd syntax.Command, first bool) string {
	for {
		switch node := cmd.(type) {
		case *syntax.CallExpr:
			return commandName(node)
		case *syntax.BinaryCmd:
			if node.Op != syntax.Pipe && node.Op != syntax.PipeAll {
				return ""
			}
			if first {
				cmd = node.X.Cmd
			} else {
				cmd = node.Y.Cmd
			}
		default:
			return ""
		}
	}
}

func commandName(cmd *syntax.CallExpr) string {
	if len(cmd.Args) == 0 {
		return ""
	}
	name := literalWord(cmd.Args[0])
	if name == "" {
		return ""
	}
	return path.Base(name)
}

func literalWord(word *syntax.Word) string {
	var value strings.Builder
	for _, part := range word.Parts {
		switch word := part.(type) {
		case *syntax.Lit:
			value.WriteString(word.Value)
		case *syntax.SglQuoted:
			if word.Dollar {
				return ""
			}
			value.WriteString(word.Value)
		case *syntax.DblQuoted:
			for _, part := range word.Parts {
				lit, ok := part.(*syntax.Lit)
				if !ok {
					return ""
				}
				value.WriteString(lit.Value)
			}
		default:
			return ""
		}
	}
	return value.String()
}
