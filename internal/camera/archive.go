package camera

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Frame is one stored timelapse still.
type Frame struct {
	Name  string    `json:"name"`
	Taken time.Time `json:"taken"`
	Size  int64     `json:"bytes"`
}

// framePattern is both the naming scheme and the validator for a path segment
// arriving from the browser, so /camera/frames/<name> can never walk out of the
// archive directory.
var framePattern = regexp.MustCompile(`^frame-(\d{8}-\d{6})(?:-(\d+))?\.jpg$`)

const frameTimeLayout = "20060102-150405"

// Archive is the on-disk timelapse store: one JPEG per frame, named so that
// lexical order is chronological order.
//
// Frames are files rather than SQLite rows on purpose. The readings database is
// already on the same SD card, and a day of stills at even a modest resolution
// is tens of megabytes; keeping that out of the database means history queries
// stay fast, backups stay small, and a frame can be served straight from disk
// with no decoding step.
type Archive struct {
	dir    string
	keep   int           // maximum frames to retain, 0 = unlimited
	maxAge time.Duration // maximum frame age, 0 = unlimited

	mu sync.Mutex // serialises writes and pruning against each other
}

func NewArchive(dir string, keep int, maxAge time.Duration) (*Archive, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("camera directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("camera directory: %w", err)
	}
	return &Archive{dir: dir, keep: keep, maxAge: maxAge}, nil
}

func (a *Archive) Dir() string { return a.dir }

// Path resolves one frame name to a file path, rejecting anything that is not
// a name this package generated.
func (a *Archive) Path(name string) (string, error) {
	if !framePattern.MatchString(name) {
		return "", fmt.Errorf("not a frame name: %q", name)
	}
	return filepath.Join(a.dir, name), nil
}

// List returns every frame, oldest first.
func (a *Archive) List() ([]Frame, error) {
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return nil, err
	}
	frames := make([]Frame, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		match := framePattern.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		taken, err := time.ParseInLocation(frameTimeLayout, match[1], time.Local)
		if err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		frames = append(frames, Frame{Name: entry.Name(), Taken: taken, Size: info.Size()})
	}
	sort.Slice(frames, func(i, j int) bool { return frames[i].Name < frames[j].Name })
	return frames, nil
}

// Latest returns the newest frame, if there is one.
func (a *Archive) Latest() (Frame, bool, error) {
	frames, err := a.List()
	if err != nil || len(frames) == 0 {
		return Frame{}, false, err
	}
	return frames[len(frames)-1], true, nil
}

// Stats totals the archive for the UI, so the page can warn before the SD card
// fills up.
func (a *Archive) Stats() (count int, bytes int64, err error) {
	frames, err := a.List()
	if err != nil {
		return 0, 0, err
	}
	for _, frame := range frames {
		bytes += frame.Size
	}
	return len(frames), bytes, nil
}

// Save captures one frame into the archive. The still is written to a temporary
// file first and renamed into place, so a reader never sees a half-written JPEG
// and a failed capture leaves no stub behind.
func (a *Archive) Save(ctx context.Context, dev Device, now time.Time) (Frame, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	temp, err := os.CreateTemp(a.dir, ".capture-*.jpg")
	if err != nil {
		return Frame{}, err
	}
	tempName := temp.Name()
	temp.Close()
	defer os.Remove(tempName) // no-op once the rename below succeeds

	if err := dev.Capture(ctx, tempName); err != nil {
		return Frame{}, err
	}
	info, err := os.Stat(tempName)
	if err != nil {
		return Frame{}, err
	}

	name, err := a.freeName(now)
	if err != nil {
		return Frame{}, err
	}
	if err := os.Rename(tempName, filepath.Join(a.dir, name)); err != nil {
		return Frame{}, err
	}
	return Frame{Name: name, Taken: now.Truncate(time.Second), Size: info.Size()}, nil
}

// freeName picks a name for this second, adding a suffix if a manual capture
// lands in the same second as a scheduled one.
func (a *Archive) freeName(now time.Time) (string, error) {
	stamp := now.Format(frameTimeLayout)
	for suffix := 0; suffix < 1000; suffix++ {
		name := "frame-" + stamp + ".jpg"
		if suffix > 0 {
			name = fmt.Sprintf("frame-%s-%d.jpg", stamp, suffix)
		}
		if _, err := os.Stat(filepath.Join(a.dir, name)); os.IsNotExist(err) {
			return name, nil
		}
	}
	return "", fmt.Errorf("too many frames in the same second")
}

// Prune enforces the retention policy: frames older than maxAge go first, then
// the oldest frames above the keep count. Returns how many files were removed.
func (a *Archive) Prune(now time.Time) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	frames, err := a.List()
	if err != nil {
		return 0, err
	}

	doomed := map[string]bool{}
	if a.maxAge > 0 {
		cutoff := now.Add(-a.maxAge)
		for _, frame := range frames {
			if frame.Taken.Before(cutoff) {
				doomed[frame.Name] = true
			}
		}
	}
	if a.keep > 0 {
		if excess := len(frames) - len(doomed) - a.keep; excess > 0 {
			for _, frame := range frames {
				if excess == 0 {
					break
				}
				if !doomed[frame.Name] {
					doomed[frame.Name] = true
					excess--
				}
			}
		}
	}

	removed := 0
	for name := range doomed {
		if err := os.Remove(filepath.Join(a.dir, name)); err == nil {
			removed++
		}
	}
	return removed, nil
}
