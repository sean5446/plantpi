package logging

import (
	"fmt"
	"os"
	"sync"
)

// RotatingLog is a size-capped log file writer. Keeping rotation in the app
// avoids a shell redirect that grows forever on a small Pi disk.
type RotatingLog struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	keep     int
	file     *os.File
	size     int64
}

func NewRotatingLog(path string, maxMB, keep int) (*RotatingLog, error) {
	w := &RotatingLog{path: path, maxBytes: int64(maxMB) * 1024 * 1024, keep: keep}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *RotatingLog) open() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	w.file, w.size = f, info.Size()
	return nil
}

func (w *RotatingLog) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *RotatingLog) rotate() error {
	if err := w.file.Close(); err != nil {
		return err
	}
	w.file = nil
	// .1 is the most recent backup; shift older ones up before renaming.
	for i := w.keep - 1; i >= 1; i-- {
		from, to := fmt.Sprintf("%s.%d", w.path, i), fmt.Sprintf("%s.%d", w.path, i+1)
		if _, err := os.Stat(from); err == nil {
			if err := os.Rename(from, to); err != nil {
				return err
			}
		}
	}
	_ = os.Remove(fmt.Sprintf("%s.%d", w.path, w.keep+1))
	if _, err := os.Stat(w.path); err == nil {
		if err := os.Rename(w.path, w.path+".1"); err != nil {
			return err
		}
	}
	return w.open()
}

func (w *RotatingLog) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	return w.file.Close()
}
