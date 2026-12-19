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
	video := NewVideo(writeFrames(t, dir, 3), MP4)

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
	video := NewVideo(writeFrames(t, dir, 2), MP4)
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
	if err := NewVideo(archive, MP4).Render(context.Background()); err != ErrNoFrames {
		t.Errorf("rendering nothing returned %v, want ErrNoFrames", err)
	}
}

func TestGIFRendersAndLoops(t *testing.T) {
	dir := t.TempDir()
	gif := NewVideo(writeFrames(t, dir, 4), GIF)
	if err := gif.Render(context.Background()); err != nil {
		t.Fatalf("render: %v", err)
	}
	if !gif.Ready() {
		t.Fatal("no GIF on disk after a successful render")
	}
	// Written as a GIF whatever the temporary name said.
	head := make([]byte, 6)
	file, err := os.Open(gif.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Read(head); err != nil {
		t.Fatal(err)
	}
	if string(head) != "GIF89a" {
		t.Errorf("file starts with %q, want a GIF header", head)
	}
	// The MP4 and the GIF are different files, so building one must not
	// overwrite the other.
	if gif.Path() == NewVideo(gif.archive, MP4).Path() {
		t.Error("both formats render to the same path")
	}
}

// A capped render still has to cover the whole archive: sampling the newest
// frames would turn a year of growth into a film of last week.
func TestSampleFramesSpansTheWholeArchive(t *testing.T) {
	frames := make([]Frame, 1000)
	for i := range frames {
		frames[i] = Frame{Taken: time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local).Add(time.Duration(i) * time.Hour)}
	}

	picked := sampleFrames(frames, 240)
	if len(picked) != 240 {
		t.Fatalf("got %d frames, want 240", len(picked))
	}
	if !picked[0].Taken.Equal(frames[0].Taken) {
		t.Error("sample does not start at the oldest frame")
	}
	if !picked[len(picked)-1].Taken.Equal(frames[len(frames)-1].Taken) {
		t.Error("sample does not end at the newest frame")
	}
	for i := 1; i < len(picked); i++ {
		if !picked[i].Taken.After(picked[i-1].Taken) {
			t.Fatalf("frame %d is not after the one before it", i)
		}
	}
}

func TestSampleFramesLeavesShortArchivesAlone(t *testing.T) {
	frames := make([]Frame, 5)
	if got := sampleFrames(frames, 240); len(got) != 5 {
		t.Errorf("got %d frames, want all 5", len(got))
	}
	if got := sampleFrames(frames, 0); len(got) != 5 {
		t.Errorf("an uncapped format dropped frames: got %d, want 5", len(got))
	}
}

// ffmpeg resolves paths inside a concat script against the script's own
// directory, not the working directory, and the script is written to the
// temporary directory. A relatively configured archive -- which is how the
// service runs, with -camera-dir frames -- therefore sent ffmpeg looking
// under /tmp until the entries were made absolute.
func TestVideoRendersFromARelativeArchiveDir(t *testing.T) {
	dir := t.TempDir()
	writeFrames(t, dir, 2)

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Dir(dir)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })

	archive, err := NewArchive(filepath.Base(dir), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewVideo(archive, MP4).Render(context.Background()); err != nil {
		t.Fatalf("rendering from a relative archive dir: %v", err)
	}
}

func TestConcatQuoteEscapesASingleQuote(t *testing.T) {
	if got, want := concatQuote("/home/pat's pi/frames"), `'/home/pat'\''s pi/frames'`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
