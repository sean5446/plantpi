package main

import (
	"bytes"
	"errors"
	"flag"
	"strings"
	"testing"
	"time"
)

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := LoadConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" || cfg.Plug != "WeMo Switch" || cfg.Pin != "GPIO4" || cfg.AirSensor != "am2302" {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if cfg.ADCAddr != 0x48 || cfg.DHTInterval != time.Minute ||
		cfg.LightInterval != time.Minute || cfg.SpectrumInterval != 5*time.Minute ||
		// Five minutes, deliberately: a row a minute is several times the
		// SD-card writes for resolution the 24-hour chart cannot draw.
		cfg.SoilInterval != 5*time.Minute || cfg.HistoryInterval != 5*time.Minute ||
		cfg.DB != "plantpi.db" || cfg.LogFile != "plantpi.log" ||
		cfg.LogMaxMB != 1 || cfg.LogKeep != 3 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if len(cfg.Soil) != 4 {
		t.Errorf("got %d probes, want 4", len(cfg.Soil))
	}
}

func TestLoadConfigOverrides(t *testing.T) {
	cfg, err := LoadConfig([]string{
		"-demo", "-addr", "127.0.0.1:9090", "-dht-interval", "45s",
		"-soil-names", "Plant A,Plant B",
		"-soil-dry", "0.5,0.6", "-soil-wet", "2.5,2.6",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Demo || cfg.Addr != "127.0.0.1:9090" {
		t.Errorf("unexpected config: %+v", cfg)
	}
	// Demo clamps every interval to 2s so the preview stays lively.
	if cfg.DHTInterval != 2*time.Second || cfg.SpectrumInterval != 2*time.Second {
		t.Errorf("demo intervals = %v/%v, want 2s", cfg.DHTInterval, cfg.SpectrumInterval)
	}
	if len(cfg.Soil) != 2 || cfg.Soil[1].Name != "Plant B" || cfg.Soil[0].WetV != 2.5 {
		t.Errorf("unexpected soil config: %+v", cfg.Soil)
	}
}

func TestLoadConfigHelp(t *testing.T) {
	if _, err := LoadConfig([]string{"--help"}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("LoadConfig(--help) error = %v, want flag.ErrHelp", err)
	}
}

func TestPrintHelp(t *testing.T) {
	var buf bytes.Buffer
	PrintHelp(&buf)
	out := buf.String()
	for _, want := range []string{
		"Usage: plantpi",
		"General:",
		"Sensors:",
		"Soil probes:",
		"-soil-names",
		"-adc-addr",
		"-i2c",
		"Examples:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("help output missing %q:\n%s", want, out)
		}
	}
}

func TestPrintHelpListsEveryFlag(t *testing.T) {
	var buf bytes.Buffer
	PrintHelp(&buf)
	out := buf.String()

	fs, _ := newFlagSet()
	fs.VisitAll(func(f *flag.Flag) {
		if !strings.Contains(out, "-"+f.Name) {
			t.Errorf("help output does not mention -%s", f.Name)
		}
	})
}

func TestLoadConfigErrors(t *testing.T) {
	for _, args := range [][]string{
		{"-adc-addr", "nope"},
		// dht22 is now a valid alias for am2302; dht12 is the one plantpi
		// has no verified decoder for and must refuse.
		{"-air", "dht12"},
		{"-air", "bme280"},
		{"-soil-names", "a,b,c,d,e"},
		{"-not-a-flag"},
	} {
		if _, err := LoadConfig(args); err == nil {
			t.Errorf("LoadConfig(%v) unexpectedly succeeded", args)
		}
	}
}

func TestCameraFlags(t *testing.T) {
	cfg, err := LoadConfig([]string{
		"-camera-dir", "/tmp/frames", "-camera-interval", "30m",
		"-camera-keep", "500", "-camera-max-age", "72h", "-camera-rotation", "180",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CameraDir != "/tmp/frames" || cfg.CameraInterval != 30*time.Minute ||
		cfg.CameraKeep != 500 || cfg.CameraMaxAge != 72*time.Hour || cfg.CameraRotation != 180 {
		t.Errorf("camera config = %+v", cfg)
	}
	if !cfg.Camera {
		t.Error("the camera should be on by default")
	}

	for _, args := range [][]string{
		{"-camera-focus", "sideways"},
		{"-camera-rotation", "90"},
		{"-camera-quality", "0"},
		{"-camera-width", "8"},
		{"-camera-dir", ""},
	} {
		if _, err := LoadConfig(args); err == nil {
			t.Errorf("LoadConfig%v was accepted", args)
		}
	}

	// Demo mode speeds the timelapse up so a preview actually moves.
	demo, err := LoadConfig([]string{"-demo"})
	if err != nil {
		t.Fatal(err)
	}
	if demo.CameraInterval > 2*time.Second {
		t.Errorf("demo camera interval = %v, want it shortened", demo.CameraInterval)
	}
}

// The I2C bus is pinned rather than discovered. "First available" is the
// lowest-numbered bus, and attaching a camera brings up /dev/i2c-0 for its own
// mux, which would silently move every sensor onto an empty bus.
func TestI2CBusDefaultsToTheHeaderBus(t *testing.T) {
	cfg, err := LoadConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.I2CBus != "1" {
		t.Errorf("default I2C bus = %q, want \"1\"", cfg.I2CBus)
	}
	cfg, err = LoadConfig([]string{"-i2c", "/dev/i2c-3"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.I2CBus != "/dev/i2c-3" {
		t.Errorf("overridden I2C bus = %q, want \"/dev/i2c-3\"", cfg.I2CBus)
	}
}

// The capture backend is validated up front. "auto" is the default so one
// binary serves a Pi with a camera module and a board that has no CSI
// connector, without the user having to know which is which.
func TestCameraBackendFlag(t *testing.T) {
	cfg, err := LoadConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	// The device defaults to auto rather than a node number: /dev/videoN is
	// assignment order, not identity, and a board with a hardware video
	// codec can hand the codec video0 on one boot and the camera on the next.
	if cfg.CameraBackend != "auto" || cfg.CameraDevice != "auto" {
		t.Errorf("defaults = %q/%q, want auto for both", cfg.CameraBackend, cfg.CameraDevice)
	}
	for _, backend := range []string{"auto", "rpicam", "usb", "USB"} {
		if _, err := LoadConfig([]string{"-camera-backend", backend}); err != nil {
			t.Errorf("-camera-backend %q rejected: %v", backend, err)
		}
	}
	if _, err := LoadConfig([]string{"-camera-backend", "webcam"}); err == nil {
		t.Error("an unknown backend should be rejected at startup, not at the first capture")
	}
	cfg, err = LoadConfig([]string{"-camera-backend", "usb", "-camera-device", "/dev/video2"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CameraBackend != "usb" || cfg.CameraDevice != "/dev/video2" {
		t.Errorf("got %q/%q, want usb and /dev/video2", cfg.CameraBackend, cfg.CameraDevice)
	}
}

// -dht named a family the project has outgrown, since the air sensor may now
// be an I2C part that is not a DHT at all. The old spelling has to keep
// working rather than breaking an existing unit file.
func TestAirSensorFlagAndItsDeprecatedAlias(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "am2302"},
		{[]string{"-air", "sht4x"}, "sht4x"},
		{[]string{"-air", "sht41"}, "sht4x"},
		{[]string{"-dht", "dht22"}, "am2302"},
		{[]string{"-dht", "dht11"}, "dht11"},
		// Both given: the new spelling wins, being the one reached for last.
		{[]string{"-dht", "dht11", "-air", "sht4x"}, "sht4x"},
	} {
		cfg, err := LoadConfig(tc.args)
		if err != nil {
			t.Errorf("LoadConfig(%v): %v", tc.args, err)
			continue
		}
		if cfg.AirSensor != tc.want {
			t.Errorf("LoadConfig(%v) air sensor = %q, want %q", tc.args, cfg.AirSensor, tc.want)
		}
	}
	// The rejection has to name the flag the user actually typed.
	if _, err := LoadConfig([]string{"-dht", "dht12"}); err == nil || !strings.Contains(err.Error(), "-dht") {
		t.Errorf("error = %v, want it to name -dht", err)
	}
	if _, err := LoadConfig([]string{"-air", "dht12"}); err == nil || !strings.Contains(err.Error(), "-air") {
		t.Errorf("error = %v, want it to name -air", err)
	}
}
