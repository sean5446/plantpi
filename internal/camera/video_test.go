package camera

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// writeFrames drops n tiny JPEGs into an archive, an hour apart, so the
// renderer has something real to assemble.
func writeFrames(t *testing.T, dir string, n int) *Archive {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	start := time.Date(2026, 3, 1, 9, 0, 0, 0, time.Local)
	for i := 0; i < n; i++ {
		name := "frame-" + start.Add(time.Duration(i)*time.Hour).Format(frameTimeLayout) + ".jpg"
		cmd := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", "color=c=green:s=64x48:d=1", "-frames:v", "1",
			filepath.Join(dir, name))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("making test frame: %v: %s", err, out)
		}
	}
	archive, err := NewArchive(dir, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func TestVideoRendersTheArchive(t *testing.T) {
	dir := t.TempDir()
	video := NewVideo(writeFrames(t, dir, 3))

	if video.Ready() {
		t.Fatal("an empty archive directory reports a finished film")
	}
	if err := video.Render(context.Background()); err != nil {
		t.Fatalf("render: %v", err)
	}
	if !video.Ready() {
		t.Fatal("after a successful render there is no file")
	}

	state := video.State()
	if state.Frames != 3 {
		t.Errorf("film covers %d frames, want 3", state.Frames)
	}
	if state.Rendering {
		t.Error("still marked as rendering after it finished")
	}
	if state.Error != "" {
		t.Errorf("unexpected error: %s", state.Error)
	}
	if state.Bytes <= 0 {
		t.Error("finished film reports no size")
	}
	// The video belongs beside the frames but must not look like one, or
	// the retention policy would eventually delete it.
	if info, err := os.Stat(video.Path()); err != nil {
		t.Fatal(err)
	} else if framePattern.MatchString(info.Name()) {
		t.Errorf("%s matches the frame naming scheme, so Prune would remove it", info.Name())
	}
	frames, err := video.archive.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 3 {
		t.Errorf("archive lists %d frames, want 3: the video is being counted as a still", len(frames))
	}
}

// A film is stale once the camera has captured something it does not contain.
func TestVideoGoesStaleWhenAFrameArrives(t *testing.T) {
	dir := t.TempDir()
	video := NewVideo(writeFrames(t, dir, 2))
	if err := video.Render(context.Background()); err != nil {
		t.Fatalf("render: %v", err)
	}
	if video.Stale() {
		t.Error("a film built from every frame reports itself stale")
	}

	writeFrames(t, dir, 4) // the later two are new
	if !video.Stale() {
		t.Error("a film missing the newest frames does not report itself stale")
	}
}

func TestVideoRefusesAnEmptyArchive(t *testing.T) {
	archive, err := NewArchive(t.TempDir(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewVideo(archive).Render(context.Background()); err != ErrNoFrames {
		t.Errorf("rendering nothing returned %v, want ErrNoFrames", err)
	}
}
