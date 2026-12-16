package camera

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// v4l2Binaries are the capture tools for a USB webcam, in preference order.
// ffmpeg is the only entry today; the slice exists so the lookup matches the
// rpicam path rather than being a special case.
var v4l2Binaries = []string{"ffmpeg"}

// ErrNoFFmpeg means no USB capture tool is installed. Like ErrNoBinary this is
// a packaging problem rather than an unplugged camera, and says so.
var ErrNoFFmpeg = errors.New("no ffmpeg binary on PATH (install ffmpeg)")

// v4l2FrameRate is the frame rate warm-up is counted in. UVC webcams almost
// universally stream 30fps at the resolutions used here, and the figure only
// decides how many frames are thrown away before the one that is kept, so
// being a little out costs a fraction of a second rather than a usable frame.
const v4l2FrameRate = 30

// v4l2MaxWarmupFrames caps the discard run. A warm-up longer than three
// seconds is a misconfiguration, and without a cap it would be a very slow
// capture rather than an obvious error.
const v4l2MaxWarmupFrames = 90

// V4L2 captures through ffmpeg from a USB (UVC) webcam, for boards with no
// Raspberry Pi camera stack: the Orange Pi Zero 2W and friends have no CSI
// connector at all, and even where one exists the rpicam tools need Broadcom's
// ISP pipeline, which is not something a non-Pi board can supply.
//
// Autofocus and exposure are not controlled here. A UVC camera runs its own
// autofocus in firmware, which is why Options.Autofocus is ignored by this
// backend; the warm-up frames below are what gives that firmware time to
// settle before the frame that gets kept.
type V4L2 struct {
	bin  string
	dev  string
	opts Options
	// sysfs is the kernel's video4linux directory, injected so Describe can
	// be tested off a Linux box.
	sysfs string
}

// v4l2Sysfs is where the kernel publishes a name for each video node.
const v4l2Sysfs = "/sys/class/video4linux"

// v4l2ByID lists video nodes by stable identity. Only USB devices appear
// here, which is the distinction that matters: /dev/videoN numbering is
// assignment order, not identity, so a board with a hardware video codec can
// hand the codec /dev/video0 on one boot and the camera on the next. A
// platform codec never gets a by-id entry.
const v4l2ByID = "/dev/v4l/by-id"

// AutoDevice asks for the camera to be found rather than named.
const AutoDevice = "auto"

// defaultV4L2Device is the fallback when nothing can be discovered, which is
// right often enough to be worth trying before giving up.
const defaultV4L2Device = "/dev/video0"

// captureSuffix marks the capture node of a device. A UVC webcam exposes
// several nodes and only the first is the one frames come from; the others
// carry metadata.
const captureSuffix = "-video-index0"

// pickDevice resolves the configured device, discovering one when asked to.
func pickDevice(device, byIDDir string) string {
	device = strings.TrimSpace(device)
	if device != "" && device != AutoDevice {
		return device
	}
	if found := firstUSBCamera(byIDDir); found != "" {
		return found
	}
	return defaultV4L2Device
}

// firstUSBCamera returns the stable path of the first USB capture node, or ""
// when there is none. Sorted so that two cameras give a stable answer rather
// than whichever the directory happened to list first.
func firstUSBCamera(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), captureSuffix) {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return filepath.Join(dir, names[0])
}

// kernelName reads the human-readable name the kernel gives a video node, for
// example "HD Pro Webcam C920". Returns "" when the node is not a video device
// or the kernel published no name, which is not an error worth surfacing: it
// only costs a nicer label.
func kernelName(sysfs, device string) string {
	// A by-id path is a symlink to the real node, and only the node's own
	// name appears in sysfs. Resolving first is what lets a stable path
	// still report "HD Pro Webcam C920" rather than falling back to the
	// name of the capture tool.
	if resolved, err := filepath.EvalSymlinks(device); err == nil {
		device = resolved
	}
	node := filepath.Base(device)
	if !strings.HasPrefix(node, "video") {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(sysfs, node, "name"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// DetectV4L2 reports which webcam is on a node, for the startup log line. It
// reads the kernel's own view rather than running a tool, because the failure
// worth catching early is an absent node -- an unplugged webcam, or one that
// enumerated as a different number -- and os.Stat finds that immediately.
func DetectV4L2(device string) (string, error) {
	device = pickDevice(device, v4l2ByID)
	if _, err := os.Stat(device); err != nil {
		return "", fmt.Errorf("%s is not there: check the webcam is plugged in and see /dev/video*", device)
	}
	if name := kernelName(v4l2Sysfs, device); name != "" {
		return name + " (" + device + ")", nil
	}
	return device, nil
}

// NewV4L2 locates ffmpeg and records which device node to read. Like
// NewRPiCam it does not touch the hardware: an unplugged webcam is reported by
// the first capture, in the same place every other device failure appears.
func NewV4L2(device string, opts Options) (*V4L2, error) {
	opts = opts.withDefaults()
	if opts.Rotation != 0 && opts.Rotation != 180 {
		return nil, fmt.Errorf("camera rotation must be 0 or 180, got %d", opts.Rotation)
	}
	if device == "" {
		device = "/dev/video0"
	}
	bin := opts.Binary
	if bin == "" {
		bin = lookupBinary(v4l2Binaries)
	}
	if bin == "" {
		return nil, ErrNoFFmpeg
	}
	return &V4L2{bin: bin, dev: pickDevice(device, v4l2ByID), opts: opts, sysfs: v4l2Sysfs}, nil
}

// Describe prefers the name the kernel gives the device ("HD Pro Webcam C920")
// over the name of the tool reading it, since that is what identifies the
// hardware on the dashboard. The tool name is the fallback.
func (c *V4L2) Describe() string {
	if name := kernelName(c.sysfs, c.dev); name != "" {
		return name + " (" + c.dev + ")"
	}
	return filepath.Base(c.bin) + " (" + c.dev + ")"
}

// warmupFrames converts the warm-up duration into a number of frames to read
// and throw away. The first frame off a UVC camera is routinely dark and out
// of focus, so this is not padding: it is the difference between a usable
// picture of the plant and a brown smear.
func (c *V4L2) warmupFrames() int {
	frames := int(c.opts.Timeout.Seconds() * v4l2FrameRate)
	if frames < 1 {
		return 1
	}
	if frames > v4l2MaxWarmupFrames {
		return v4l2MaxWarmupFrames
	}
	return frames
}

// args builds the ffmpeg command line. Split out so the tests can read it
// without a camera, a webcam or even a Linux kernel.
func (c *V4L2) args(dest string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	args = append(args, "-f", "v4l2")
	// "auto" means ask for nothing and let ffmpeg negotiate; any other value
	// is passed through, so an unusual webcam can be named explicitly.
	if format := strings.TrimSpace(c.opts.InputFormat); format != "" && format != "auto" {
		args = append(args, "-input_format", format)
	}
	args = append(args,
		"-video_size", strconv.Itoa(c.opts.Width)+"x"+strconv.Itoa(c.opts.Height),
		"-i", c.dev,
		// Read a run of frames and let each overwrite the last, so the file
		// left behind is the final, settled one. -update is what makes the
		// image muxer rewrite one path instead of numbering a sequence.
		"-frames:v", strconv.Itoa(c.warmupFrames()),
		"-update", "1",
	)
	if c.opts.Rotation == 180 {
		args = append(args, "-vf", "hflip,vflip")
	}
	args = append(args, "-q:v", strconv.Itoa(jpegScale(c.opts.Quality)), "-y", dest)
	return args
}

// Capture reads one settled frame. The command is bounded the same way the
// rpicam path is, so a webcam that stops streaming cannot wedge the sampler.
func (c *V4L2) Capture(ctx context.Context, dest string) error {
	ctx, cancel := context.WithTimeout(ctx, c.opts.Timeout+20*time.Second)
	defer cancel()

	if err := runCapture(ctx, c.bin, c.args(dest)); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(c.bin), err)
	}
	info, err := os.Stat(dest)
	if err != nil || info.Size() == 0 {
		return fmt.Errorf("%s produced no image", filepath.Base(c.bin))
	}
	return nil
}

// jpegScale maps this package's 1..100 JPEG quality onto ffmpeg's -q:v, which
// runs the other way: 2 is the best quality it will encode and 31 the worst.
// The two scales are inverted with respect to each other, so a higher number
// in the flag has to become a lower one here.
func jpegScale(quality int) int {
	switch {
	case quality >= 100:
		return 2
	case quality <= 1:
		return 31
	}
	const best, worst = 2, 31
	return worst - (quality-1)*(worst-best)/99
}
