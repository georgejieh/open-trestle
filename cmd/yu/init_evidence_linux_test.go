package main

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A pipe named as a saved copy is refused and never opened.
func TestEvidenceDigestRefusesAPipe(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	refused := make(chan error, 1)
	go func() {
		_, err := initEvidenceDigest(pipe)
		refused <- err
	}()
	select {
	case err := <-refused:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("pipe: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the pipe was opened")
	}
}
