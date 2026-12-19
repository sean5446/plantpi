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
	VideoFPS = 12
)

// Format is one way of packaging the archive.
type Format struct {
	Name   string // what the page calls it
	File   string // filename inside the archive directory
	Type   string // MIME type
	Width  int
	Height int
	// MaxFrames caps how many stills go in, sampled evenly across the whole
	// span rather than truncated, so a capped render still covers the same
	// period at a coarser step. Zero means every frame.
	MaxFrames int
}

// MP4 is the archive in full: H.264 holds a year of stills in a few
// megabytes, seeks, and plays at a size worth looking at.
var MP4 = Format{
	Name: "MP4", File: "timelapse.mp4", Type: "video/mp4",
	Width: 1280, Height: 720,
}

// GIF is the one you can paste anywhere. It plays in an <img>, loops on its
// own and needs no player, which is what makes it the right thing to drop in
// a README or a message -- but it stores every frame as its own 256-colour
// image with no motion compensation, so it is an order of magnitude larger
// per second than the MP4 and bands the greens that make up most of the
// picture. Hence the smaller frame, the capped length, and a palette built
// from the footage instead of a fixed one.
var GIF = Format{
	Name: "GIF", File: "timelapse.gif", Type: "image/gif",
	Width: 480, Height: 270, MaxFrames: 240,
}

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
	format  Format
	ffmpeg  string

	mu    sync.Mutex
	state VideoState
}

func NewVideo(archive *Archive, format Format) *Video {
	return &Video{archive: archive, format: format, ffmpeg: "ffmpeg"}
}

// Format is how this renderer packages the archive.
func (v *Video) Format() Format { return v.format }

// Path is where the finished video lives. It sits beside the frames, where
// the archive's own listing ignores it: List matches the frame naming scheme,
// so the video is never counted as a still nor swept up by Prune.
func (v *Video) Path() string { return filepath.Join(v.archive.Dir(), v.format.File) }

func (v *Video) State() VideoState {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.state
}

// Ready reports whether a rendered video is on disk.
func (v *Video) Ready() bool {
	return v.Size() > 0
}

// Size is the finished file's size, read from disk rather than from render
// state: the file outlives the process that built it, and after a restart
// the state is empty while the film is still perfectly good.
func (v *Video) Size() int64 {
	info, err := os.Stat(v.Path())
	if err != nil {
		return 0
	}
	return info.Size()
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
	newest := frames[len(frames)-1].Taken
	frames = sampleFrames(frames, v.format.MaxFrames)

	list, err := v.writeConcatList(frames)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer os.Remove(list)

	// Written to a temporary name and renamed into place, so a reader
	// streaming the old video never sees a half-written replacement.
	tmp := v.Path() + ".new"
	defer os.Remove(tmp)

	cmd := exec.CommandContext(ctx, v.ffmpeg, v.args(list, tmp)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return 0, time.Time{}, ctx.Err()
		}
		return 0, time.Time{}, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmp, v.Path()); err != nil {
		return 0, time.Time{}, err
	}
	// The newest frame reported is the archive's, not the sample's, so a
	// capped GIF is not treated as permanently out of date.
	return len(frames), newest, nil
}

// fit scales each still into the output frame and pads the remainder, so a
// change to the capture resolution part-way through the archive cannot stop
// the render: ffmpeg refuses to concatenate stills of differing shapes.
func (v *Video) fit() string {
	return fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:flags=lanczos,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,setsar=1",
		v.format.Width, v.format.Height, v.format.Width, v.format.Height)
}

func (v *Video) args(list, out string) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "concat", "-safe", "0", "-i", list,
	}
	if v.format.File == GIF.File {
		// One pass: the stream is split, a palette is generated from the
		// footage itself and then applied. A fixed palette turns a frame
		// that is mostly leaf into a handful of flat green steps.
		args = append(args,
			"-filter_complex", v.fit()+",split[a][b];[a]palettegen=stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=5:diff_mode=rectangle",
			"-r", fmt.Sprint(VideoFPS),
			"-loop", "0",
			"-f", "gif", out)
		return args
	}
	return append(args,
		"-vf", v.fit(),
		"-r", fmt.Sprint(VideoFPS),
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23",
		"-pix_fmt", "yuv420p", "-movflags", "+faststart",
		// Stated rather than inferred: the output carries a .new suffix
		// until it is renamed into place, and ffmpeg picks the container
		// from the extension unless it is told.
		"-f", "mp4", out)
}

// sampleFrames thins a long archive down to max frames, spread evenly over
// the whole span. Taking the newest max frames instead would quietly turn a
// year of growth into a film of last week.
func sampleFrames(frames []Frame, max int) []Frame {
	if max <= 0 || len(frames) <= max {
		return frames
	}
	picked := make([]Frame, 0, max)
	step := float64(len(frames)-1) / float64(max-1)
	for i := 0; i < max; i++ {
		picked = append(picked, frames[int(float64(i)*step+0.5)])
	}
	return picked
}

// writeConcatList builds ffmpeg's concat script. The demuxer is used rather
// than a filename pattern because the archive has gaps -- a frame the
// retention policy removed, or a capture that failed -- and a pattern would
// stop at the first missing number.
func (v *Video) writeConcatList(frames []Frame) (string, error) {
	// Absolute, because ffmpeg resolves a path inside a concat script
	// against the script's own directory rather than the working directory.
	// The script lives in the temporary directory and the archive is often
	// configured relatively -- the service runs with -camera-dir frames --
	// so relative entries sent ffmpeg looking in /tmp/frames.
	dir, err := filepath.Abs(v.archive.Dir())
	if err != nil {
		return "", err
	}

	file, err := os.CreateTemp("", "plantpi-timelapse-*.txt")
	if err != nil {
		return "", err
	}
	defer file.Close()

	var script strings.Builder
	seconds := 1.0 / float64(VideoFPS)
	for _, frame := range frames {
		fmt.Fprintf(&script, "file %s\nduration %.5f\n", concatQuote(filepath.Join(dir, frame.Name)), seconds)
	}
	// The concat demuxer gives the last entry no duration of its own, so it
	// is repeated: without this the closing frame is dropped, and the last
	// frame is the one you most want to see.
	fmt.Fprintf(&script, "file %s\n", concatQuote(filepath.Join(dir, frames[len(frames)-1].Name)))

	if _, err := file.WriteString(script.String()); err != nil {
		return "", err
	}
	return file.Name(), nil
}

// concatQuote wraps a path for ffmpeg's concat script, where a single quote
// inside a quoted string is closed, escaped and reopened. Frame names are
// generated and safe, but the archive directory comes from a flag.
func concatQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
