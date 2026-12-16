package update

import (
	"testing"
	"time"
)

func TestWaitExitReturnsForAGoneProcess(t *testing.T) {
	start := time.Now()
	waitExit(999999)
	waitExit(0)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("waiting for a gone pid took %v", d)
	}
}
