package main

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

type executionSource struct {
	downloadLine uint
	extractLine  uint
}

// archiveExtraction recognizes extraction with a single archive and an optional
// destination. Unknown options or operands leave the extraction untracked.
func archiveExtraction(args []*syntax.Word, tar bool) (archive, directory string) {
	extract := !tar
	for i := 0; i < len(args); i++ {
		option := literalWord(args[i])
		switch {
		case tar && option == "--extract":
			extract = true
		case tar && (option == "--file" || option == "--directory"):
			if i+1 == len(args) {
				return "", ""
			}
			i++
			if option == "--file" && archive == "" {
				archive = extractionPath(args[i])
			} else if option == "--directory" && directory == "" {
				directory = extractionPath(args[i])
			} else {
				return "", ""
			}
			if archive == "" && option == "--file" || directory == "" && option == "--directory" {
				return "", ""
			}
		case strings.HasPrefix(option, "-") && !strings.HasPrefix(option, "--"):
			if len(option) < 2 {
				return "", ""
			}
			for j, flag := range option[1:] {
				switch {
				case tar && flag == 'x':
					extract = true
				case tar && strings.ContainsRune("zjJv", flag):
				case !tar && strings.ContainsRune("oqn", flag):
				case tar && (flag == 'f' || flag == 'C') || !tar && flag == 'd':
					if j != len(option)-2 || i+1 == len(args) {
						return "", ""
					}
					i++
					value := extractionPath(args[i])
					if value == "" {
						return "", ""
					}
					if flag == 'f' && archive == "" {
						archive = value
					} else if flag != 'f' && directory == "" {
						directory = value
					} else {
						return "", ""
					}
				default:
					return "", ""
				}
			}
		case tar || archive != "":
			return "", ""
		default:
			archive = extractionPath(args[i])
			if archive == "" {
				return "", ""
			}
		}
	}
	if !extract || archive == "" {
		return "", ""
	}
	if directory == "" {
		directory = "."
	}
	if directory != "/" {
		directory = strings.TrimRight(directory, "/")
	}
	return archive, directory
}

func extractionPath(word *syntax.Word) string {
	if strings.HasPrefix(literalWord(word), "-") {
		return ""
	}
	return simplePath(word)
}

func extractedSource(target string, directories map[string]executionSource) executionSource {
	if len(directories) == 0 || target == "" || target == "/" || hasParentComponent(target) {
		return executionSource{}
	}
	// Prefer the closest matching ancestor and require a slash boundary.
	for parent := target; ; {
		i := strings.LastIndexByte(parent, '/')
		if i < 0 {
			break
		}
		if i == 0 {
			return directories["/"]
		}
		parent = strings.TrimRight(parent[:i], "/")
		if source, ok := directories[parent]; ok {
			return source
		}
	}
	if !strings.ContainsRune(target, 0) || strings.HasPrefix(target, "./") {
		// A literal relative path, or an explicit ./ prefix, is within cwd.
		return directories["."]
	}
	return executionSource{}
}

func hasParentComponent(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}
