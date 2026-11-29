package main

import (
	"bytes"
	"os"
	"testing"
)

// The home screen needs a real terminal on both sides and no TERM=dumb; a
// pseudo-terminal stands in for one. NO_COLOR only turns its colors off.
func TestHomeInteractiveNeedsATerminalWithoutDumbTerm(t *testing.T) {
	_, terminal := openTestPTY(t)
	t.Setenv("TERM", "xterm-256color")
	if !homeInteractive(terminal, terminal) {
		t.Fatal("a terminal on both sides was not interactive")
	}
	if homeInteractive(terminal, &bytes.Buffer{}) || homeInteractive(&bytes.Buffer{}, terminal) {
		t.Fatal("a pipe on one side was treated as interactive")
	}
	// /dev/null is a character device but not a terminal: a script that
	// runs `trestle </dev/null >/dev/null` keeps the usage text and exit 2.
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if homeInteractive(null, null) || homeInteractive(terminal, null) || homeInteractive(null, terminal) {
		t.Fatal("/dev/null was treated as a terminal")
	}
	t.Setenv("NO_COLOR", "1")
	if !homeInteractive(terminal, terminal) {
		t.Fatal("NO_COLOR turned the app off")
	}
	t.Setenv("TERM", "dumb")
	if homeInteractive(terminal, terminal) {
		t.Fatal("TERM=dumb did not keep the usage text")
	}
}
