package main

import (
	"bytes"
	"os"
	"testing"
)

func TestStatusOutput(t *testing.T) {
	tests := []struct {
		marker statusMarker
		color  bool
		want   string
	}{
		{statusPending, true, "scancurl: \x1b[33m[~]\x1b[0m Test 42\n"},
		{statusPassed, true, "scancurl: \x1b[32m[v]\x1b[0m Test 42\n"},
		{statusFailed, true, "scancurl: \x1b[31m[x]\x1b[0m Test 42\n"},
		{statusPending, false, "scancurl: [~] Test 42\n"},
		{statusPassed, false, "scancurl: [v] Test 42\n"},
		{statusFailed, false, "scancurl: [x] Test 42\n"},
	}
	for _, tt := range tests {
		var out bytes.Buffer
		status := statusOutput{writer: &out, color: tt.color}
		status.printf(tt.marker, "Test %d", 42)
		if got := out.String(); got != tt.want {
			t.Errorf("status %q with color %t = %q, want %q", tt.marker, tt.color, got, tt.want)
		}
	}
}

func TestStatusOutputOnNonTerminal(t *testing.T) {
	var buffer bytes.Buffer
	if newStatusOutput(&buffer).color {
		t.Fatal("enabled color on a buffer")
	}

	file, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if newStatusOutput(file).color {
		t.Fatal("enabled color on a regular file")
	}

	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if newStatusOutput(null).color {
		t.Fatal("enabled color on the null device")
	}

	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer write.Close()
	if newStatusOutput(write).color {
		t.Fatal("enabled color on a pipe")
	}
}
