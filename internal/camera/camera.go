package camera

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"
)

// Status values match the sensor statuses in the main package, so the camera
// gets exactly the same coloured dot and "needs attention" treatment as the
// DHT12 or a soil probe. A test in the main package asserts they stay in step.
const (
	StatusOK           = "ok"
	StatusWarning      = "warning"
	StatusDisconnected = "disconnected"
)

// ErrDisabled is returned by every capture path when -camera=false.
var ErrDisabled = errors.New("camera capture is disabled")

// Snapshot is a point-in-time copy of the camera state, read by the web layer
// and /status. Like the sensor snapshot it never touches hardware.
type Snapshot struct {
	Enabled    bool       `json:"enabled"`
	Device     string     `json:"device"`
	OK         bool       `json:"ok"`
	Error      string     `json:"error,omitempty"`
	Status     string     `json:"status"`
	LastGood   *time.Time `json:"last_capture,omitempty"`
	AgeSeconds *int       `json:"age_seconds,omitempty"`
	Frames     int        `json:"frames"`
	Bytes      int64      `json:"bytes"`
	Latest     *Frame     `json:"latest,omitempty"`
	Oldest     *Frame     `json:"oldest,omitempty"`
	Dir        string     `json:"dir"`
}

// Camera runs the timelapse loop and serves the live still. One capture at a
// time: the camera stack allows a single user, so a live refresh arriving
// during a timelapse capture waits rather than failing.
type Camera struct {
	dev     Device
	archive *Archive
	enabled bool

	// liveMin throttles the live view. A still on a Pi Zero 2 W costs a second
	// or two of CPU, so a browser left open on the Camera tab must not be able
	// to starve the sampling loop.
	liveMin time.Duration

	capMu sync.Mutex // one capture at a time, across live and timelapse

	mu       sync.RWMutex
	snap     Snapshot
	interval time.Duration
	live     []byte
	liveAt   time.Time
	changed  chan struct{}
}

func New(dev Device, archive *Archive, enabled bool, liveMin, interval time.Duration) *Camera {
	name := "none"
	if dev != nil {
		name = dev.Describe()
	}
	c := &Camera{
		dev: dev, archive: archive, enabled: enabled,
		liveMin:  liveMin,
		interval: interval,
		changed:  make(chan struct{}, 1),
		snap: Snapshot{
			Enabled: enabled,
			Device:  name,
			Error:   "waiting for the first capture",
		},
	}
	if archive != nil {
		c.snap.Dir = archive.Dir()
	}
	if !enabled {
		c.snap.Error = ErrDisabled.Error()
	}
	c.refreshArchiveStats()
	return c
}

// SetDeviceError records a camera that could not be constructed at all (no
// rpicam-still on PATH, for example). It reports that reason on every request
// instead of failing silently, mirroring how realSampler keeps a per-device
// error string.
func (c *Camera) SetDeviceError(message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.OK = false
	c.snap.Error = message
}

func (c *Camera) Enabled() bool { return c.enabled }

// LiveEvery is the live-view throttle, which the page uses as its refresh rate.
func (c *Camera) LiveEvery() time.Duration { return c.liveMin }

func (c *Camera) SetInterval(d time.Duration) {
	if d < time.Second {
		d = time.Second
	}
	c.mu.Lock()
	c.interval = d
	c.mu.Unlock()
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

func (c *Camera) Interval() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.interval
}

// Snapshot returns the current state with the derived status and frame age.
func (c *Camera) Snapshot() Snapshot {
	c.mu.RLock()
	snap := c.snap
	c.mu.RUnlock()

	switch {
	case !c.enabled:
		snap.Status = "" // disabled hardware is not a fault to report
	case snap.OK:
		snap.Status = StatusOK
	case snap.LastGood != nil:
		snap.Status = StatusWarning
	default:
		snap.Status = StatusDisconnected
	}
	if snap.LastGood != nil {
		age := int(time.Since(*snap.LastGood).Seconds())
		if age < 0 {
			age = 0
		}
		snap.AgeSeconds = &age
	}
	return snap
}

func (c *Camera) Frames() ([]Frame, error) {
	if c.archive == nil {
		return nil, nil
	}
	return c.archive.List()
}

// Open returns an open file for one stored frame, validating the name.
func (c *Camera) Open(name string) (*os.File, error) {
	if c.archive == nil {
		return nil, errors.New("no frame archive")
	}
	path, err := c.archive.Path(name)
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}

// unavailable distinguishes a camera that was switched off from one that could
// not be opened, so the page can say which it is.
func (c *Camera) unavailable() error {
	if !c.enabled {
		return ErrDisabled
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.snap.Error != "" {
		return errors.New(c.snap.Error)
	}
	return errors.New("no camera device")
}

// CaptureFrame takes one timelapse frame and prunes the archive.
func (c *Camera) CaptureFrame(ctx context.Context) (Frame, error) {
	if !c.enabled || c.dev == nil || c.archive == nil {
		return Frame{}, c.unavailable()
	}

	c.capMu.Lock()
	frame, err := c.archive.Save(ctx, c.dev, time.Now())
	c.capMu.Unlock()
	if err != nil {
		c.markErr(err)
		return Frame{}, err
	}

	if removed, err := c.archive.Prune(time.Now()); err != nil {
		log.Printf("camera: pruning frames: %v", err)
	} else if removed > 0 {
		log.Printf("camera: pruned %d old frame(s)", removed)
	}

	c.markOK(frame.Taken)
	return frame, nil
}

// Live returns the most recent live still, capturing a fresh one only if the
// cached frame is older than the throttle. The boolean reports whether this
// call actually went to the hardware, which the tests assert on.
func (c *Camera) Live(ctx context.Context) ([]byte, time.Time, error) {
	if !c.enabled || c.dev == nil {
		return nil, time.Time{}, c.unavailable()
	}

	c.mu.RLock()
	cached, cachedAt := c.live, c.liveAt
	c.mu.RUnlock()
	if cached != nil && time.Since(cachedAt) < c.liveMin {
		return cached, cachedAt, nil
	}

	c.capMu.Lock()
	defer c.capMu.Unlock()
	// Another request may have refreshed the still while we waited for the lock.
	c.mu.RLock()
	cached, cachedAt = c.live, c.liveAt
	c.mu.RUnlock()
	if cached != nil && time.Since(cachedAt) < c.liveMin {
		return cached, cachedAt, nil
	}

	temp, err := os.CreateTemp("", "plantpi-live-*.jpg")
	if err != nil {
		return nil, time.Time{}, err
	}
	path := temp.Name()
	temp.Close()
	defer os.Remove(path)

	if err := c.dev.Capture(ctx, path); err != nil {
		c.markErr(err)
		return nil, time.Time{}, err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		c.markErr(err)
		return nil, time.Time{}, err
	}

	now := time.Now()
	c.mu.Lock()
	c.live, c.liveAt = body, now
	c.mu.Unlock()
	c.markOK(now)
	return body, now, nil
}

// Run captures a timelapse frame on the configured interval. The first frame is
// taken immediately so a fresh install shows something straight away, and a new
// interval from the config page resets the ticker without a restart.
func (c *Camera) Run(ctx context.Context) {
	if !c.enabled {
		return
	}
	if _, err := c.CaptureFrame(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("camera: first capture: %v", err)
	}

	ticker := time.NewTicker(c.Interval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.changed:
			ticker.Reset(c.Interval())
		case <-ticker.C:
			if _, err := c.CaptureFrame(ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("camera: capture: %v", err)
			}
		}
	}
}

func (c *Camera) markOK(now time.Time) {
	c.mu.Lock()
	c.snap.OK = true
	c.snap.Error = ""
	stamp := now
	c.snap.LastGood = &stamp
	c.mu.Unlock()
	c.refreshArchiveStats()
}

func (c *Camera) markErr(err error) {
	c.mu.Lock()
	c.snap.OK = false
	c.snap.Error = err.Error()
	c.mu.Unlock()
}

// refreshArchiveStats re-reads the directory listing. It runs after a capture
// rather than on every page load, so a browser refresh never costs a directory
// scan of thousands of files.
func (c *Camera) refreshArchiveStats() {
	if c.archive == nil {
		return
	}
	frames, err := c.archive.List()
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Frames = len(frames)
	c.snap.Bytes = 0
	for _, frame := range frames {
		c.snap.Bytes += frame.Size
	}
	c.snap.Latest, c.snap.Oldest = nil, nil
	if len(frames) > 0 {
		newest, oldest := frames[len(frames)-1], frames[0]
		c.snap.Latest, c.snap.Oldest = &newest, &oldest
	}
}
