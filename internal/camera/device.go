// Package camera captures stills from a Raspberry Pi camera module and keeps a
// timelapse archive of them on disk.
//
// Capture is done by shelling out to the rpicam-* (formerly libcamera-*) tools
// rather than binding libcamera directly: the project cross-compiles with
// CGO_ENABLED=0 for the Pi Zero 2 W, which rules out a cgo binding, and the
// command-line tools are part of a stock Raspberry Pi OS install.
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
	return o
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
		for _, name := range stillBinaries {
			if path, err := exec.LookPath(name); err == nil {
				bin = path
				break
			}
		}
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

	cmd := exec.CommandContext(ctx, c.bin, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(c.bin), captureError(err, stderr.String()))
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

// Detect asks the firmware which camera modules it can see. It is used for one
// startup log line, so a missing ribbon cable is obvious before the first
// capture interval elapses.
func Detect(ctx context.Context) (string, error) {
	var bin string
	for _, name := range listBinaries {
		if path, err := exec.LookPath(name); err == nil {
			bin = path
			break
		}
	}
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
