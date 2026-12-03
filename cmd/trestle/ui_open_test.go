package main

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// The browser opener is waited for once it exits, so trestle ui collects no
// exited children.
func TestBrowserOpenerIsReaped(t *testing.T) {
	exited, err := startReaped(exec.Command(os.Args[0], "-test.run=^$"))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("the program failed: %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("the program was not waited for")
	}
}
