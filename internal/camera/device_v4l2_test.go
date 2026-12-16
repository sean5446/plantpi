package camera

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeFFmpeg builds a stand-in capture tool that writes to whatever path it is
// given last, so the command can be exercised without a webcam.
func fakeFFmpeg(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\nfor a in \"$@\"; do dest=\"$a\"; done\n" + body
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func argValue(args []string, flag string) (string, bool) {
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

func TestV4L2BuildsAnFfmpegCommand(t *testing.T) {
	cam, err := NewV4L2("/dev/video2", Options{Binary: "/usr/bin/ffmpeg", Width: 1280, Height: 720})
	if err != nil {
		t.Fatal(err)
	}
	args := cam.args("/tmp/out.jpg")

	for flag, want := range map[string]string{
		"-f":            "v4l2",
		"-input_format": "mjpeg",
		"-video_size":   "1280x720",
		"-i":            "/dev/video2",
	} {
		if got, ok := argValue(args, flag); !ok || got != want {
			t.Errorf("%s = %q (present %v), want %q", flag, got, ok, want)
		}
	}
	// The destination must be last, because the fake tool above -- and the
	// real image muxer -- treat the trailing argument as the output path.
	if args[len(args)-1] != "/tmp/out.jpg" {
		t.Errorf("last arg = %q, want the destination", args[len(args)-1])
	}
	if args[len(args)-2] != "-y" {
		t.Errorf("destination is not preceded by -y: %v", args[len(args)-2:])
	}
	// Without -update the image muxer numbers a sequence instead of
	// rewriting one file, and every frame of the warm-up run would be kept.
	if got, ok := argValue(args, "-update"); !ok || got != "1" {
		t.Error("missing -update 1, so the warm-up frames would not overwrite each other")
	}
}

// "auto" is the escape hatch for a webcam with no MJPEG mode: ffmpeg then
// negotiates for itself rather than being told a format the camera cannot give.
func TestV4L2AutoInputFormatAsksForNothing(t *testing.T) {
	cam, err := NewV4L2("/dev/video0", Options{Binary: "/usr/bin/ffmpeg", InputFormat: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := argValue(cam.args("/tmp/out.jpg"), "-input_format"); ok {
		t.Errorf("-input_format = %q, want it left off entirely", got)
	}
	// Anything else is passed through verbatim.
	named, err := NewV4L2("/dev/video0", Options{Binary: "/usr/bin/ffmpeg", InputFormat: "yuyv422"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := argValue(named.args("/tmp/out.jpg"), "-input_format"); got != "yuyv422" {
		t.Errorf("-input_format = %q, want yuyv422", got)
	}
}

// Warm-up is expressed in time but spent in frames: the first frame off a UVC
// camera is dark and unfocused, and these are the ones thrown away.
func TestV4L2WarmupBecomesDiscardedFrames(t *testing.T) {
	for _, tc := range []struct {
		warmup time.Duration
		want   int
	}{
		{2 * time.Second, 60},            // the default
		{time.Second, 30},                //
		{time.Hour, v4l2MaxWarmupFrames}, // capped, not a ten-minute capture
	} {
		cam, err := NewV4L2("/dev/video0", Options{Binary: "/usr/bin/ffmpeg", Timeout: tc.warmup})
		if err != nil {
			t.Fatal(err)
		}
		if got := cam.warmupFrames(); got != tc.want {
			t.Errorf("warmup %v = %d frames, want %d", tc.warmup, got, tc.want)
		}
	}
}

// The two quality scales run in opposite directions, which is exactly the kind
// of mapping that gets silently inverted.
func TestJPEGQualityMapsOntoFfmpegScale(t *testing.T) {
	if got := jpegScale(100); got != 2 {
		t.Errorf("quality 100 = %d, want 2 (ffmpeg's best)", got)
	}
	if got := jpegScale(1); got != 31 {
		t.Errorf("quality 1 = %d, want 31 (ffmpeg's worst)", got)
	}
	if high, low := jpegScale(90), jpegScale(20); high >= low {
		t.Errorf("quality 90 -> %d and 20 -> %d; the scale is not inverted", high, low)
	}
	for q := 1; q <= 100; q++ {
		if got := jpegScale(q); got < 2 || got > 31 {
			t.Fatalf("quality %d = %d, outside ffmpeg's 2..31", q, got)
		}
	}
}

func TestV4L2RotationFlipsTheImage(t *testing.T) {
	upright, err := NewV4L2("/dev/video0", Options{Binary: "/usr/bin/ffmpeg"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := argValue(upright.args("/tmp/o.jpg"), "-vf"); ok {
		t.Error("an unrotated capture should not run a filter")
	}
	flipped, err := NewV4L2("/dev/video0", Options{Binary: "/usr/bin/ffmpeg", Rotation: 180})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := argValue(flipped.args("/tmp/o.jpg"), "-vf"); got != "hflip,vflip" {
		t.Errorf("-vf = %q, want hflip,vflip", got)
	}
	if _, err := NewV4L2("/dev/video0", Options{Binary: "/usr/bin/ffmpeg", Rotation: 90}); err == nil {
		t.Error("90 degrees should be rejected, as it is for the Pi backend")
	}
}

func TestV4L2CaptureWritesAnImage(t *testing.T) {
	bin := fakeFFmpeg(t, "printf 'jpeg-bytes' > \"$dest\"\n")
	cam, err := NewV4L2("/dev/video0", Options{Binary: bin})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "frame.jpg")
	if err := cam.Capture(context.Background(), dest); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(dest); err != nil || string(body) != "jpeg-bytes" {
		t.Errorf("captured %q, %v", body, err)
	}
}

// A tool that exits 0 having written nothing is a real failure mode, and it
// must not be recorded as a good frame.
func TestV4L2RejectsAnEmptyCapture(t *testing.T) {
	bin := fakeFFmpeg(t, ": > \"$dest\"\n")
	cam, err := NewV4L2("/dev/video0", Options{Binary: bin})
	if err != nil {
		t.Fatal(err)
	}
	err = cam.Capture(context.Background(), filepath.Join(t.TempDir(), "frame.jpg"))
	if err == nil || !strings.Contains(err.Error(), "produced no image") {
		t.Errorf("error = %v, want a complaint about an empty image", err)
	}
}

// The webcam's own error text is what belongs on the dashboard, exactly as it
// is for the Pi backend.
func TestV4L2KeepsFfmpegsMessage(t *testing.T) {
	bin := fakeFFmpeg(t, "echo '/dev/video0: No such file or directory' >&2\nexit 1\n")
	cam, err := NewV4L2("/dev/video0", Options{Binary: bin})
	if err != nil {
		t.Fatal(err)
	}
	err = cam.Capture(context.Background(), filepath.Join(t.TempDir(), "frame.jpg"))
	if err == nil || !strings.Contains(err.Error(), "No such file or directory") {
		t.Errorf("error = %v, want ffmpeg's own message", err)
	}
}

// The dashboard should name the webcam, not the tool reading it.
func TestV4L2DescribePrefersTheKernelName(t *testing.T) {
	sysfs := t.TempDir()
	if err := os.MkdirAll(filepath.Join(sysfs, "video0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sysfs, "video0", "name"), []byte("HD Pro Webcam C920\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cam, err := NewV4L2("/dev/video0", Options{Binary: "/usr/bin/ffmpeg"})
	if err != nil {
		t.Fatal(err)
	}
	cam.sysfs = sysfs
	if got, want := cam.Describe(), "HD Pro Webcam C920 (/dev/video0)"; got != want {
		t.Errorf("Describe() = %q, want %q", got, want)
	}
	// With no kernel name to read, the tool name is the honest fallback.
	cam.sysfs = filepath.Join(sysfs, "nothing-here")
	if got, want := cam.Describe(), "ffmpeg (/dev/video0)"; got != want {
		t.Errorf("fallback Describe() = %q, want %q", got, want)
	}
}

// An absent node is the failure worth catching at startup: an unplugged webcam,
// or one that enumerated as a different number.
func TestDetectV4L2ReportsAnAbsentNode(t *testing.T) {
	_, err := DetectV4L2(filepath.Join(t.TempDir(), "video9"))
	if err == nil || !strings.Contains(err.Error(), "/dev/video*") {
		t.Errorf("error = %v, want advice to look at /dev/video*", err)
	}
}

// /dev/videoN numbering is assignment order, not identity. On a board with a
// hardware video codec the codec can take video0 on one boot and the camera
// on the next, so a configured node number is not a stable way to name a
// webcam. Only USB devices get a by-id entry, which is the distinction.
func TestPickDeviceFindsTheUSBCamera(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"usb-046d_HD_Pro_Webcam_C920_4EF4B09F-video-index0",
		"usb-046d_HD_Pro_Webcam_C920_4EF4B09F-video-index1",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := pickDevice("auto", dir)
	want := filepath.Join(dir, "usb-046d_HD_Pro_Webcam_C920_4EF4B09F-video-index0")
	if got != want {
		t.Errorf("pickDevice = %q, want the index0 capture node %q", got, want)
	}
}

// Metadata nodes must not be chosen: frames only come from index0.
func TestPickDeviceIgnoresNonCaptureNodes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "usb-cam-video-index1"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := pickDevice("auto", dir); got != "/dev/video0" {
		t.Errorf("pickDevice = %q, want the fallback when only metadata nodes exist", got)
	}
}

func TestPickDeviceKeepsAnExplicitNode(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "usb-cam-video-index0"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := pickDevice("/dev/video3", dir); got != "/dev/video3" {
		t.Errorf("pickDevice = %q, want the explicitly configured node", got)
	}
}

func TestPickDeviceFallsBackWithNoByIDDir(t *testing.T) {
	if got := pickDevice("auto", filepath.Join(t.TempDir(), "absent")); got != "/dev/video0" {
		t.Errorf("pickDevice = %q, want /dev/video0", got)
	}
}
