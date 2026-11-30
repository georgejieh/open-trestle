// Package wallclock reads the wall clock without ever going back.
package wallclock

import (
	"sync/atomic"
	"time"
)

var process forward

// Now is the current UTC time. Readings never go back within the process: a
// wall-clock correction holds time at the latest reading until the wall clock
// passes it, so a later step never dates before an earlier one.
func Now() time.Time { return process.at(time.Now()) }

// forward keeps the latest wall reading in Unix nanoseconds.
type forward struct{ latest atomic.Int64 }

func (f *forward) at(now time.Time) time.Time {
	reading := now.UnixNano()
	for {
		latest := f.latest.Load()
		if reading <= latest {
			return time.Unix(0, latest).UTC()
		}
		if f.latest.CompareAndSwap(latest, reading) {
			return time.Unix(0, reading).UTC()
		}
	}
}
