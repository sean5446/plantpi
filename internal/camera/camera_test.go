package camera

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// failingDevice stands in for an unplugged camera module.
type failingDevice struct{ err error }

func (f failingDevice) Capture(context.Context, string) error { return f.err }
func (f failingDevice) Describe() string                      { return "broken camera" }

func newTestCamera(t *testing.T, dev Device) (*Camera, *Archive) {
	t.Helper()
	archive, err := NewArchive(filepath.Join(t.TempDir(), "frames"), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return New(dev, archive, true, 50*time.Millisecond, time.Minute), archive
}

func TestFakeProducesDecodableJPEG(t *testing.T) {
	fake := NewFake()
	dest := filepath.Join(t.TempDir(), "still.jpg")
	if err := fake.Capture(context.Background(), dest); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	image, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("demo frame is not a valid JPEG: %v", err)
	}
	if bounds := image.Bounds(); bounds.Dx() != fake.Width || bounds.Dy() != fake.Height {
		t.Errorf("frame is %v, want %dx%d", bounds, fake.Width, fake.Height)
	}
}

// The demo timelapse is only worth watching if consecutive frames differ.
func TestFakeSceneChangesOverTime(t *testing.T) {
	fake := NewFake()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	fake.Now = func() time.Time { return base }
	dir := t.TempDir()

	first := filepath.Join(dir, "a.jpg")
	second := filepath.Join(dir, "b.jpg")
	if err := fake.Capture(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	fake.Now = func() time.Time { return base.Add(fake.GrowthCycle / 2) }
	if err := fake.Capture(context.Background(), second); err != nil {
		t.Fatal(err)
	}

	a, _ := os.ReadFile(first)
	b, _ := os.ReadFile(second)
	if bytes.Equal(a, b) {
		t.Error("the plant did not change between frames, so a demo timelapse would be static")
	}
}

func TestCaptureFrameStoresAndLists(t *testing.T) {
	cam, archive := newTestCamera(t, NewFake())
	frame, err := cam.CaptureFrame(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if frame.Size == 0 {
		t.Error("stored frame is empty")
	}

	frames, err := cam.Frames()
	if err != nil || len(frames) != 1 || frames[0].Name != frame.Name {
		t.Fatalf("frames = %+v, err = %v", frames, err)
	}
	if _, err := os.Stat(filepath.Join(archive.Dir(), frame.Name)); err != nil {
		t.Errorf("frame file is missing: %v", err)
	}

	snap := cam.Snapshot()
	if snap.Status != StatusOK || !snap.OK || snap.Frames != 1 || snap.Latest == nil {
		t.Errorf("snapshot after a good capture = %+v", snap)
	}
	if snap.AgeSeconds == nil {
		t.Error("snapshot has no frame age")
	}
}

// A capture that never succeeded is disconnected; one that used to work is a
// warning, exactly like a soil probe.
func TestStatusDegradesLikeASensor(t *testing.T) {
	broken := failingDevice{err: errors.New("No cameras available!")}
	cam, _ := newTestCamera(t, broken)

	if _, err := cam.CaptureFrame(context.Background()); err == nil {
		t.Fatal("a broken camera reported success")
	}
	snap := cam.Snapshot()
	if snap.Status != StatusDisconnected {
		t.Errorf("status = %q, want disconnected", snap.Status)
	}
	if snap.Error != "No cameras available!" {
		t.Errorf("error = %q, want the tool's own message", snap.Error)
	}

	// A camera that worked once keeps its last-good time, so losing it later is
	// a warning rather than a cold disconnection.
	cam.markOK(time.Now())
	cam.markErr(broken.err)
	if got := cam.Snapshot().Status; got != StatusWarning {
		t.Errorf("status after losing a working camera = %q, want warning", got)
	}
}

func TestDisabledCameraIsNotAFault(t *testing.T) {
	cam := New(nil, nil, false, time.Second, time.Minute)
	snap := cam.Snapshot()
	if snap.Status != "" {
		t.Errorf("disabled camera status = %q, want empty so it raises no warning", snap.Status)
	}
	if _, err := cam.CaptureFrame(context.Background()); !errors.Is(err, ErrDisabled) {
		t.Errorf("CaptureFrame error = %v, want ErrDisabled", err)
	}
	if _, _, err := cam.Live(context.Background()); !errors.Is(err, ErrDisabled) {
		t.Errorf("Live error = %v, want ErrDisabled", err)
	}
	cam.Run(context.Background()) // must return immediately rather than loop
}

// The live view must not let an open browser tab drive the camera flat out.
func TestLiveViewIsThrottled(t *testing.T) {
	fake := NewFake()
	cam, _ := newTestCamera(t, fake)

	if _, _, err := cam.Live(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, _, err := cam.Live(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := fake.Captures(); got != 1 {
		t.Errorf("%d captures for six rapid requests, want 1", got)
	}

	time.Sleep(60 * time.Millisecond) // past the 50ms throttle
	if _, _, err := cam.Live(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := fake.Captures(); got != 2 {
		t.Errorf("%d captures after the throttle expired, want 2", got)
	}
}

func TestArchiveRejectsPathTraversal(t *testing.T) {
	archive, err := NewArchive(t.TempDir(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"../../etc/passwd", "frame-20261207-201103.jpg/../x", "plantpi.db",
		"frame-2026-12-07.jpg", "", "frame-20261207-201103.JPG",
	} {
		if _, err := archive.Path(name); err == nil {
			t.Errorf("archive accepted %q", name)
		}
	}
	if _, err := archive.Path("frame-20261207-201103.jpg"); err != nil {
		t.Errorf("archive rejected its own frame name: %v", err)
	}
	if _, err := archive.Path("frame-20261207-201103-2.jpg"); err != nil {
		t.Errorf("archive rejected a same-second frame name: %v", err)
	}
}

func TestPruneKeepsNewestAndDropsStale(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 20, 0, 0, 0, time.Local)

	// Ten frames one hour apart, oldest first.
	archive, err := NewArchive(dir, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	fake := NewFake()
	fake.Width, fake.Height = 32, 32
	for i := 9; i >= 0; i-- {
		if _, err := archive.Save(context.Background(), fake, now.Add(-time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	// Age limit first: only frames within the last 4 hours survive.
	aged, err := NewArchive(dir, 0, 4*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aged.Prune(now); err != nil {
		t.Fatal(err)
	}
	frames, err := aged.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 5 {
		t.Fatalf("%d frames survived the age limit, want 5", len(frames))
	}

	// Then the count limit keeps the newest two.
	capped, err := NewArchive(dir, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if removed, err := capped.Prune(now); err != nil || removed != 3 {
		t.Fatalf("pruned %d frames (err %v), want 3", removed, err)
	}
	frames, err = capped.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 {
		t.Fatalf("%d frames left, want 2", len(frames))
	}
	if !frames[1].Taken.Equal(now) {
		t.Errorf("newest surviving frame is %v, want the most recent one", frames[1].Taken)
	}
}

// Two captures in the same second must not overwrite each other, which happens
// when a manual capture lands on top of a scheduled one.
func TestSameSecondFramesGetDistinctNames(t *testing.T) {
	archive, err := NewArchive(t.TempDir(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	fake := NewFake()
	fake.Width, fake.Height = 32, 32
	now := time.Date(2026, 12, 7, 20, 11, 3, 0, time.Local)
	first, err := archive.Save(context.Background(), fake, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := archive.Save(context.Background(), fake, now)
	if err != nil {
		t.Fatal(err)
	}
	if first.Name == second.Name {
		t.Fatalf("both frames are called %q", first.Name)
	}
	frames, err := archive.List()
	if err != nil || len(frames) != 2 {
		t.Fatalf("frames = %+v, err = %v", frames, err)
	}
}

// A failed capture must leave nothing behind, not a zero-byte frame that the
// timelapse would then play.
func TestFailedCaptureLeavesNoFile(t *testing.T) {
	archive, err := NewArchive(t.TempDir(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Save(context.Background(), failingDevice{err: errors.New("boom")}, time.Now()); err == nil {
		t.Fatal("a failing capture reported success")
	}
	entries, err := os.ReadDir(archive.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("failed capture left %d file(s) behind", len(entries))
	}
}

func TestCaptureErrorKeepsTheToolsMessage(t *testing.T) {
	err := captureError(errors.New("exit status 1"), "[0:12:34.5] [1234] INFO Camera camera_manager.cpp:325\nNo cameras available!\n")
	if err.Error() != "No cameras available!" {
		t.Errorf("captureError = %q, want the plain tool message", err)
	}
}

// A frame taken in the dark is a black rectangle, so the loop asks the gate
// before each scheduled capture. The first frame is exempt: it is the startup
// check that the camera works at all.
func TestGateSkipsScheduledFramesButNotTheFirst(t *testing.T) {
	fake := NewFake()
	cam, archive := newTestCamera(t, fake)
	cam.SetInterval(5 * time.Millisecond)

	var dark atomic.Bool
	dark.Store(true)
	cam.SetGate(func() (bool, string) { return !dark.Load(), "grow light is off" })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { cam.Run(ctx); close(done) }()

	// Long enough for many ticks; every one of them should be skipped.
	time.Sleep(80 * time.Millisecond)
	frames, err := archive.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 {
		t.Fatalf("got %d frames while the light was off, want only the startup frame", len(frames))
	}

	dark.Store(false)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if frames, err = archive.List(); err == nil && len(frames) > 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if len(frames) < 2 {
		t.Fatalf("got %d frames after the light came on, want the timelapse to resume", len(frames))
	}
}

// Nothing gates a capture someone asked for by hand.
func TestGateDoesNotBlockAnExplicitCapture(t *testing.T) {
	cam, _ := newTestCamera(t, NewFake())
	cam.SetGate(func() (bool, string) { return false, "grow light is off" })
	if _, err := cam.CaptureFrame(context.Background()); err != nil {
		t.Fatalf("explicit capture refused: %v", err)
	}
}

// Seven deploys in half an hour once put seven near-identical frames in the
// timelapse. A restart is not a reason for a frame.
func TestRecentFrameSuppressesTheStartupCapture(t *testing.T) {
	dir := t.TempDir()
	archive, err := NewArchive(dir, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	cam := New(nil, archive, true, time.Second, time.Hour)
	now := time.Now()

	if _, ok := cam.recentEnoughFrame(now); ok {
		t.Error("an empty archive must still get its first frame")
	}

	fresh := Frame{Name: "frame-fresh.jpg", Taken: now.Add(-10 * time.Minute)}
	stale := Frame{Name: "frame-stale.jpg", Taken: now.Add(-90 * time.Minute)}

	if _, ok := cam.recentEnoughFrameFor(fresh, now); !ok {
		t.Error("a frame from 10 minutes ago should suppress a startup capture on an hourly interval")
	}
	if _, ok := cam.recentEnoughFrameFor(stale, now); ok {
		t.Error("a frame older than the interval must not suppress the capture")
	}
}

// A suppressed capture must not leave the camera looking broken.
func TestAdoptedFrameCountsAsTheLastCapture(t *testing.T) {
	dir := t.TempDir()
	archive, err := NewArchive(dir, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	cam := New(nil, archive, true, time.Second, time.Hour)
	if snap := cam.Snapshot(); snap.Status == StatusOK {
		t.Fatal("a camera that has not captured yet should not report ok")
	}

	taken := time.Now().Add(-5 * time.Minute)
	cam.adoptFrame(Frame{Name: "frame-x.jpg", Taken: taken})

	snap := cam.Snapshot()
	if snap.Status != StatusOK {
		t.Errorf("status = %q, want ok after adopting a recent frame", snap.Status)
	}
	if snap.LastGood == nil || !snap.LastGood.Equal(taken) {
		t.Errorf("last capture = %v, want %v", snap.LastGood, taken)
	}
	if snap.Error != "" {
		t.Errorf("error = %q, want it cleared", snap.Error)
	}
}
