package camera

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Rendering settings. At four frames a day a 12 fps video covers a month in
// about ten seconds, which is the pace that makes growth visible without
// turning a season into a blur.
const (
	// VideoFPS is exported so the page can say how long the film runs.
	VideoFPS    = 12
	videoWidth  = 1280
	videoHeight = 720
	videoName   = "timelapse.mp4"
)

// ErrNoFrames is returned when there is nothing to assemble yet.
var ErrNoFrames = errors.New("no frames to assemble")

// VideoState is what the page shows about the rendered timelapse.
type VideoState struct {
	Rendering bool       `json:"rendering"`
	Frames    int        `json:"frames,omitempty"`
	Bytes     int64      `json:"bytes,omitempty"`
	Built     *time.Time `json:"built,omitempty"`
	// Newest is the most recent frame in the finished video. The archive
	// having something newer is what makes the video stale, and comparing
	// frame times rather than file times keeps that true after a restore.
	Newest *time.Time `json:"newest,omitempty"`
	Error  string     `json:"error,omitempty"`
}

// Video renders the archive's stills into one MP4 with ffmpeg, which is
// already a dependency for capture on a USB webcam.
//
// Assembling on demand rather than keeping a running encode means a frame
// deleted by the retention policy simply stops appearing: there is no second
// copy of the archive to keep in step with the first.
type Video struct {
	archive *Archive
	ffmpeg  string

	mu    sync.Mutex
	state VideoState
}

func NewVideo(archive *Archive) *Video {
	return &Video{archive: archive, ffmpeg: "ffmpeg"}
}

// Path is where the finished video lives. It sits beside the frames, where
// the archive's own listing ignores it: List matches the frame naming scheme,
// so the video is never counted as a still nor swept up by Prune.
func (v *Video) Path() string { return filepath.Join(v.archive.Dir(), videoName) }

func (v *Video) State() VideoState {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.state
}

// Ready reports whether a rendered video is on disk.
func (v *Video) Ready() bool {
	info, err := os.Stat(v.Path())
	return err == nil && info.Size() > 0
}

// Stale reports whether the archive has gained a frame since the video was
// built, so the page can offer a re-render instead of silently serving an
// out-of-date film.
func (v *Video) Stale() bool {
	state := v.State()
	if state.Newest == nil {
		return v.Ready()
	}
	latest, ok, err := v.archive.Latest()
	if err != nil || !ok {
		return false
	}
	return latest.Taken.After(*state.Newest)
}

// Render assembles the video. Only one render runs at a time; a second caller
// is told so rather than queued, because two ffmpeg processes on four small
// cores finish slower than one and both want the same output file.
func (v *Video) Render(ctx context.Context) error {
	v.mu.Lock()
	if v.state.Rendering {
		v.mu.Unlock()
		return errors.New("a render is already running")
	}
	v.state.Rendering = true
	v.state.Error = ""
	v.mu.Unlock()

	frames, newest, err := v.run(ctx)

	v.mu.Lock()
	defer v.mu.Unlock()
	v.state.Rendering = false
	if err != nil {
		v.state.Error = err.Error()
		return err
	}
	built := time.Now()
	var bytes int64
	if info, statErr := os.Stat(v.Path()); statErr == nil {
		bytes = info.Size()
	}
	v.state = VideoState{Frames: frames, Bytes: bytes, Built: &built, Newest: &newest}
	return nil
}

func (v *Video) run(ctx context.Context) (int, time.Time, error) {
	frames, err := v.archive.List()
	if err != nil {
		return 0, time.Time{}, err
	}
	if len(frames) == 0 {
		return 0, time.Time{}, ErrNoFrames
	}

	list, err := v.writeConcatList(frames)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer os.Remove(list)

	// Written to a temporary name and renamed into place, so a reader
	// streaming the old video never sees a half-written replacement.
	tmp := v.Path() + ".new"
	defer os.Remove(tmp)

	cmd := exec.CommandContext(ctx, v.ffmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "concat", "-safe", "0", "-i", list,
		// Every frame is forced to one size: the capture resolution is a
		// startup flag, so an archive can span a change to it, and ffmpeg
		// refuses to concatenate stills that disagree about their shape.
		"-vf", fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,setsar=1",
			videoWidth, videoHeight, videoWidth, videoHeight),
		"-r", fmt.Sprint(VideoFPS),
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23",
		"-pix_fmt", "yuv420p", "-movflags", "+faststart",
		// Stated rather than inferred: the output carries a .new suffix
		// until it is renamed into place, and ffmpeg picks the container
		// from the extension unless it is told.
		"-f", "mp4", tmp,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return 0, time.Time{}, ctx.Err()
		}
		return 0, time.Time{}, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmp, v.Path()); err != nil {
		return 0, time.Time{}, err
	}
	return len(frames), frames[len(frames)-1].Taken, nil
}

// writeConcatList builds ffmpeg's concat script. The demuxer is used rather
// than a filename pattern because the archive has gaps -- a frame the
// retention policy removed, or a capture that failed -- and a pattern would
// stop at the first missing number.
func (v *Video) writeConcatList(frames []Frame) (string, error) {
	file, err := os.CreateTemp("", "plantpi-timelapse-*.txt")
	if err != nil {
		return "", err
	}
	defer file.Close()

	var script strings.Builder
	seconds := 1.0 / float64(VideoFPS)
	for _, frame := range frames {
		fmt.Fprintf(&script, "file '%s'\nduration %.5f\n", filepath.Join(v.archive.Dir(), frame.Name), seconds)
	}
	// The concat demuxer gives the last entry no duration of its own, so it
	// is repeated: without this the closing frame is dropped, and the last
	// frame is the one you most want to see.
	fmt.Fprintf(&script, "file '%s'\n", filepath.Join(v.archive.Dir(), frames[len(frames)-1].Name))

	if _, err := file.WriteString(script.String()); err != nil {
		return "", err
	}
	return file.Name(), nil
}
