package syntaxwasm

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

var queryProcessCycleTime = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryProcessCycleTime")

// processWork is the CPU cycles that all of the process's threads have used.
// Unlike wall-clock time it does not grow while the process waits for a CPU
// on a loaded machine, and unlike GetProcessTimes it is not counted in clock
// ticks.
func processWork(t testing.TB) uint64 {
	var cycles uint64
	if ok, _, err := queryProcessCycleTime.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&cycles))); ok == 0 {
		t.Fatal(err)
	}
	return cycles
}
