// Package camera captures stills from a Raspberry Pi camera module and keeps a
// timelapse archive of them on disk.
//
// Capture is done by shelling out to a command-line tool rather than binding
// libcamera or V4L2 directly: the project cross-compiles with CGO_ENABLED=0,
// which rules out a cgo binding, and the tools are packaged everywhere.
//
// There are two capture backends. RPiCam drives the rpicam-* tools on a
// Raspberry Pi; V4L2 drives ffmpeg against a USB webcam, for boards with no
// Raspberry Pi camera stack. They share the binary lookup, the process
// handling and the error tidying below, so a failure reads the same on the
// dashboard whichever one is in use.
package camera

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Device takes one still photograph. The rpicam implementation drives real
// hardware; Fake draws a synthetic scene for demo mode and the tests.
type Device interface {
	// Capture writes a single JPEG to dest, replacing anything already there.
	Capture(ctx context.Context, dest string) error
	// Describe names the backing hardware for the UI and the logs.
	Describe() string
}

// stillBinaries are the capture tools in preference order. Raspberry Pi OS
// bookworm onwards ships the rpicam-* names; the libcamera-* names are kept as
// a fallback for older images where they are the real binaries rather than
// symlinks.
var stillBinaries = []string{"rpicam-still", "libcamera-still"}

// listBinaries report which camera modules the firmware has detected.
var listBinaries = []string{"rpicam-hello", "libcamera-hello"}

// ErrNoBinary means no capture tool is installed, which is a packaging problem
// rather than a disconnected cable. The message says so.
var ErrNoBinary = errors.New("no rpicam-still or libcamera-still binary on PATH (install rpicam-apps)")

// Options configure a capture. Zero values fall back to sensible defaults for
// a Camera Module 3 on a Pi Zero 2 W: a modest resolution that the Zero can
// encode quickly, and enough warm-up time for autofocus and auto-exposure to
// settle before the shutter fires.
type Options struct {
	Binary    string // override the auto-detected capture tool
	Width     int
	Height    int
	Quality   int
	Timeout   time.Duration // camera warm-up before the frame is taken
	Autofocus string        // rpicam --autofocus-mode: auto, manual or continuous
	Rotation  int           // 0 or 180; the module is often mounted upside down
	// InputFormat is the V4L2 pixel format ffmpeg asks the webcam for, and is
	// ignored by the rpicam backend. MJPEG is the default because UVC cameras
	// compress on-camera: the uncompressed alternative saturates USB 2.0 well
	// before 1080p. "auto" asks for no particular format and lets ffmpeg
	// choose, which is the escape hatch for a webcam with no MJPEG mode.
	InputFormat string
}

func (o Options) withDefaults() Options {
	if o.Width <= 0 {
		o.Width = 1280
	}
	if o.Height <= 0 {
		o.Height = 720
	}
	if o.Quality <= 0 {
		o.Quality = 85
	}
	if o.Timeout <= 0 {
		o.Timeout = 2 * time.Second
	}
	if o.Autofocus == "" {
		o.Autofocus = "auto"
	}
	if o.InputFormat == "" {
		o.InputFormat = "mjpeg"
	}
	return o
}

// lookupBinary returns the first name on PATH, or "" when none is installed.
func lookupBinary(names []string) string {
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

// runCapture runs a capture tool once and reduces whatever it printed to one
// line. Both backends go through here so that a wedged camera is bounded by
// the caller's context rather than by the tool's own idea of a timeout.
func runCapture(ctx context.Context, bin string, args []string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return captureError(err, stderr.String())
	}
	return nil
}

// RPiCam captures through the rpicam-still command-line tool.
type RPiCam struct {
	bin  string
	opts Options
}

// NewRPiCam locates a capture tool. It does not touch the camera: a missing
// module is reported by the first capture, the same way a missing I²C sensor is
// reported by the first read.
func NewRPiCam(opts Options) (*RPiCam, error) {
	opts = opts.withDefaults()
	if opts.Rotation != 0 && opts.Rotation != 180 {
		return nil, fmt.Errorf("camera rotation must be 0 or 180, got %d", opts.Rotation)
	}
	bin := opts.Binary
	if bin == "" {
		bin = lookupBinary(stillBinaries)
	}
	if bin == "" {
		return nil, ErrNoBinary
	}
	return &RPiCam{bin: bin, opts: opts}, nil
}

func (c *RPiCam) Describe() string { return filepath.Base(c.bin) }

// Capture runs the still tool once. The whole command is bounded by the
// caller's context plus a generous margin, so a wedged camera stack can never
// hold the sampling loop hostage.
func (c *RPiCam) Capture(ctx context.Context, dest string) error {
	ctx, cancel := context.WithTimeout(ctx, c.opts.Timeout+20*time.Second)
	defer cancel()

	args := []string{
		"--output", dest,
		"--nopreview",
		"--timeout", strconv.FormatInt(c.opts.Timeout.Milliseconds(), 10),
		"--width", strconv.Itoa(c.opts.Width),
		"--height", strconv.Itoa(c.opts.Height),
		"--quality", strconv.Itoa(c.opts.Quality),
		"--autofocus-mode", c.opts.Autofocus,
	}
	if c.opts.Rotation == 180 {
		args = append(args, "--rotation", "180")
	}

	if err := runCapture(ctx, c.bin, args); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(c.bin), err)
	}
	// rpicam-still can exit 0 having written nothing when the pipeline stalls.
	info, err := os.Stat(dest)
	if err != nil || info.Size() == 0 {
		return fmt.Errorf("%s produced no image", filepath.Base(c.bin))
	}
	return nil
}

// captureError turns the tool's noisy stderr into one line. rpicam prints
// "No cameras available!" for an unplugged or unconfigured module, which is
// exactly what the dashboard should show.
func captureError(runErr error, stderr string) error {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") || strings.HasPrefix(line, "Made X") {
			continue // drop libcamera's INFO banner lines
		}
		return errors.New(line)
	}
	return runErr
}

// Detect names the camera for one startup log line, so an unplugged camera is
// obvious before the first capture interval elapses. It makes the same backend
// choice newCaptureDevice does, so the log never describes a camera other than
// the one that will be used.
func Detect(ctx context.Context, backend, device string) (string, error) {
	switch backend {
	case "usb":
		return DetectV4L2(device)
	case "rpicam":
		return detectRPiCam(ctx)
	}
	if lookupBinary(listBinaries) == "" {
		return DetectV4L2(device)
	}
	return detectRPiCam(ctx)
}

// detectRPiCam asks the firmware which camera modules it can see.
func detectRPiCam(ctx context.Context) (string, error) {
	bin := lookupBinary(listBinaries)
	if bin == "" {
		return "", ErrNoBinary
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, bin, "--list-cameras").CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", captureError(err, text)
	}
	if strings.Contains(text, "No cameras available") {
		return "", errors.New("no cameras available: check the ribbon cable and camera_auto_detect in config.txt")
	}
	// The interesting line looks like:
	//   0 : imx708 [4608x2592 10-bit RGGB] (/base/axi/pcie@120000/.../imx708@1a)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "0 :") {
			return strings.TrimSpace(strings.TrimPrefix(line, "0 :")), nil
		}
	}
	return text, nil
}
