package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// fileLog appends lines to %APPDATA%\BloxFarmBot\logs\app-YYYYMMDD.log and rotates at 1 MB, keeping 5 files.
type fileLog struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

func newFileLog(dir string) *fileLog {
	logs := filepath.Join(dir, "logs")
	if os.MkdirAll(logs, 0o755) != nil {
		return &fileLog{}
	}
	l := &fileLog{path: filepath.Join(logs, time.Now().Format("app-20060102.log"))}
	l.open()
	return l
}

func (l *fileLog) open() {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		l.f = nil
		return
	}
	l.f = f
	if st, err := f.Stat(); err == nil {
		l.size = st.Size()
	}
}

func (l *fileLog) rotate() {
	l.f.Close()
	for i := 4; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", l.path, i), fmt.Sprintf("%s.%d", l.path, i+1))
	}
	_ = os.Rename(l.path, l.path+".1")
	l.open()
}

func (l *fileLog) write(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return
	}
	n, _ := l.f.WriteString(line + "\n")
	l.size += int64(n)
	if l.size > 1_000_000 {
		l.rotate()
	}
}

func (l *fileLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}
