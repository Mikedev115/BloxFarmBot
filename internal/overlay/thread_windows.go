package overlay

import (
	"runtime"
	"time"
)

// lockThread pins the calling goroutine to its OS thread: a Win32 window and its message loop must stay on one thread.
func lockThread() { runtime.LockOSThread() }

func timeAfterSecond() <-chan time.Time { return time.After(time.Second) }
