package wallclock

import (
	"sync"
	"testing"
	"time"
)

func TestForwardHoldsThroughWallClockStepBack(t *testing.T) {
	var wall forward
	start := time.Date(2026, 11, 30, 9, 23, 58, 603_000_000, time.UTC)
	if got := wall.at(start); !got.Equal(start) || got.Location() != time.UTC {
		t.Fatalf("first reading=%s", got)
	}
	// A wall-clock correction moves the reading back 1.6 seconds.
	if got := wall.at(start.Add(-1600 * time.Millisecond)); !got.Equal(start) {
		t.Fatalf("stepped-back reading=%s want %s", got, start)
	}
	if got := wall.at(start.Add(-time.Millisecond)); !got.Equal(start) {
		t.Fatalf("reading before the latest=%s want %s", got, start)
	}
	later := start.Add(time.Millisecond)
	if got := wall.at(later); !got.Equal(later) {
		t.Fatalf("reading after the latest=%s want %s", got, later)
	}
}

func TestForwardConcurrentReadingsNeverGoBack(t *testing.T) {
	var wall forward
	start := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	readings := make([][]time.Time, 8)
	var group sync.WaitGroup
	for worker := range readings {
		group.Add(1)
		go func() {
			defer group.Done()
			for step := range 1000 {
				// Each worker alternates forward and stepped-back wall readings.
				offset := time.Duration(step) * time.Microsecond
				if step%3 == 0 {
					offset -= time.Second
				}
				readings[worker] = append(readings[worker], wall.at(start.Add(offset)))
			}
		}()
	}
	group.Wait()
	for worker, values := range readings {
		for index := 1; index < len(values); index++ {
			if values[index].Before(values[index-1]) {
				t.Fatalf("worker %d reading %d went back: %s before %s", worker, index, values[index], values[index-1])
			}
		}
	}
}
