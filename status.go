package main

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

type statusMarker string

const (
	statusPending statusMarker = "[~]"
	statusPassed  statusMarker = "[v]"
	statusFailed  statusMarker = "[x]"
)

type statusOutput struct {
	writer io.Writer
	color  bool
}

func newStatusOutput(writer io.Writer) statusOutput {
	file, ok := writer.(*os.File)
	return statusOutput{writer: writer, color: ok && term.IsTerminal(int(file.Fd()))}
}

func (out statusOutput) printf(marker statusMarker, format string, args ...any) {
	label := string(marker)
	if out.color {
		switch marker {
		case statusPending:
			label = "\x1b[33m" + label + "\x1b[0m"
		case statusPassed:
			label = "\x1b[32m" + label + "\x1b[0m"
		case statusFailed:
			label = "\x1b[31m" + label + "\x1b[0m"
		}
	}
	fmt.Fprintln(out.writer, "scancurl:", label, fmt.Sprintf(format, args...))
}
