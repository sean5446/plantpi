package logging

import (
	"strings"
	"sync"
)

// Buffer keeps the most recent log lines in memory so /logs and /logs.txt
// can serve them without a log file. The same lines still go to stderr for
// journalctl.
type Buffer struct {
	mu    sync.Mutex
	lines []string
	cap   int
}

func NewBuffer(capacity int) *Buffer {
	return &Buffer{cap: capacity}
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if line != "" {
			b.lines = append(b.lines, line)
		}
	}
	if len(b.lines) > b.cap {
		b.lines = append([]string(nil), b.lines[len(b.lines)-b.cap:]...)
	}
	return len(p), nil
}

func (b *Buffer) Lines(n int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 || n > len(b.lines) {
		n = len(b.lines)
	}
	return append([]string(nil), b.lines[len(b.lines)-n:]...)
}
