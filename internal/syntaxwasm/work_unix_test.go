//go:build unix

package syntaxwasm

import (
	"syscall"
	"testing"
)

// processWork is the CPU time in nanoseconds that all of the process's
// threads have used. Unlike wall-clock time it does not grow while the
// process waits for a CPU on a loaded machine.
func processWork(t testing.TB) uint64 {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatal(err)
	}
	return uint64(usage.Utime.Nano() + usage.Stime.Nano())
}
