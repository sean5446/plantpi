package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"plantpi/internal/sensors"
)

// Config holds every command-line setting in one place, so adding a new device
// (for example a status ring) only means adding fields here and wiring them in
// main.go.
type Config struct {
	Addr             string
	Plug             string
	PlugKind         string
	PlugHost         string
	Pin              string
	AirSensor        string
	I2CBus           string
	ADCAddr          uint8
	DB               string
	DHTInterval      time.Duration
	LightInterval    time.Duration
	SpectrumInterval time.Duration
	SoilInterval     time.Duration
	HistoryInterval  time.Duration
	LogFile          string
	LogMaxMB         int
	LogKeep          int
	Soil             []SoilConfig
	Demo             bool
	DemoFaults       bool

	Camera          bool
	CameraDir       string
	CameraInterval  time.Duration
	CameraKeep      int
	CameraMaxAge    time.Duration
	CameraWidth     int
	CameraHeight    int
	CameraQuality   int
	CameraWarmup    time.Duration
	CameraFocus     string
	CameraRotation  int
	CameraLiveEvery time.Duration
	CameraBackend   string
	CameraDevice    string
}

// configFlags holds the raw flag values before they are validated into Config.
type configFlags struct {
	addr          *string
	plug          *string
	plugKind      *string
	plugHost      *string
	pin           *string
	dhtType       *string
	airSensor     *string
	i2cBus        *string
	adcAddrText   *string
	dhtEvery      *time.Duration
	lightEvery    *time.Duration
	spectrumEvery *time.Duration
	soilEvery     *time.Duration
	historyEvery  *time.Duration
	db            *string
	logFile       *string
	logMaxMB      *int
	logKeep       *int
	soilNames     *string
	soilDry       *string
	soilWet       *string
	demo          *bool
	demoFaults    *bool

	camera          *bool
	cameraDir       *string
	cameraEvery     *time.Duration
	cameraKeep      *int
	cameraMaxAge    *time.Duration
	cameraWidth     *int
	cameraHeight    *int
	cameraQuality   *int
	cameraWarmup    *time.Duration
	cameraFocus     *string
	cameraRotation  *int
	cameraLiveEvery *time.Duration
	cameraBackend   *string
	cameraDevice    *string
}

// newFlagSet registers every flag in one place, so --help and parsing can never
// drift apart. The caller owns the output writer.
func newFlagSet() (*flag.FlagSet, *configFlags) {
	fs := flag.NewFlagSet("plantpi", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // print help explicitly via PrintHelp

	f := &configFlags{}
	f.addr = fs.String("addr", ":8080", "HTTP listen address (host:port)")
	f.plug = fs.String("plug", "WeMo Switch", "plug name: a WeMo friendly name to discover, or a label for other kinds")
	f.plugKind = fs.String("plug-kind", "wemo", "smart plug type: "+strings.Join(plugKinds, " or "))
	f.plugHost = fs.String("plug-host", "", "plug host/IP (required for every kind except wemo, which can discover by name)")
	f.pin = fs.String("pin", "GPIO4", "one-wire data GPIO name for a DHT-family sensor (physical pin 7 on a 40-pin Pi)")
	f.airSensor = fs.String("air", "am2302", "air temperature/humidity sensor: am2302 (aka dht22), dht11, or sht4x")
	f.dhtType = fs.String("dht", "", "deprecated alias for -air")
	// Pinned to bus 1 rather than left as "first available". Bus 1 is the
	// GPIO header's bus on every Pi with a 40-pin header, and so is where
	// these sensors are wired. "First available" means the lowest-numbered
	// bus, which is stable right up until a camera is attached: the camera
	// brings up /dev/i2c-0 for its own mux, periph then opens that instead,
	// and every sensor starts reporting an I/O error at once while the
	// wiring is untouched. Pass -i2c to override.
	f.i2cBus = fs.String("i2c", "1", "I2C bus name or number (default 1, the GPIO header bus)")
	f.adcAddrText = fs.String("adc-addr", "0x48", "ADS1115 I2C address for the soil probes (0x48 when ADDR is tied to GND)")
	f.dhtEvery = fs.Duration("dht-interval", time.Minute, "how often to read air temperature/humidity")
	f.lightEvery = fs.Duration("light-interval", time.Minute, "how often to read the VEML7700 light level")
	f.spectrumEvery = fs.Duration("spectrum-interval", 5*time.Minute, "how often to read the AS7343 spectrum")
	f.soilEvery = fs.Duration("soil-interval", 5*time.Minute, "how often to read the soil probes")
	// Five minutes, not one. Measured on an Orange Pi Zero 2W, a history
	// row a minute cost about 65 MB of SD-card writes a day once SQLite
	// was in WAL mode, and several times that before it -- flash wears by
	// erase cycle, and a row touches several pages. Raw rows are pruned
	// after a day anyway, and the hourly rollup that is kept for a year
	// averages whatever samples it finds, so this costs nothing but
	// resolution on the 24-hour chart: 288 points rather than 1440, which
	// is still more than a phone-width plot can draw distinctly.
	f.historyEvery = fs.Duration("history-interval", 5*time.Minute, "how often to write a history row")
	f.db = fs.String("db", "plantpi.db", "SQLite settings/history file (empty disables persistence)")
	f.logFile = fs.String("log-file", "plantpi.log", "log file (empty disables file logging)")
	f.logMaxMB = fs.Int("log-max-mb", 1, "rotate the log file after this many MiB")
	f.logKeep = fs.Int("log-keep", 3, "number of rotated log files to keep")
	f.soilNames = fs.String("soil-names", "soil1,soil2,soil3,soil4", "comma-separated probe names, one per ADS1115 input AIN0..AIN3")
	f.soilDry = fs.String("soil-dry", "", "comma-separated dry-soil voltages, one per probe (default 0.0)")
	f.soilWet = fs.String("soil-wet", "", "comma-separated wet-soil voltages, one per probe (default 3.0)")
	f.demo = fs.Bool("demo", false, "use simulated sensors and plug (safe local preview, no hardware)")
	f.demoFaults = fs.Bool("demo-faults", true, "in demo mode, show an example disconnected and stale probe")
	f.camera = fs.Bool("camera", true, "capture stills from the Pi camera module")
	f.cameraDir = fs.String("camera-dir", "frames", "directory holding the timelapse JPEGs")
	f.cameraEvery = fs.Duration("camera-interval", 4*time.Hour, "how often to capture a timelapse frame, while the grow light is on")
	f.cameraKeep = fs.Int("camera-keep", 2000, "maximum timelapse frames to keep (0 = unlimited)")
	f.cameraMaxAge = fs.Duration("camera-max-age", 365*24*time.Hour, "discard timelapse frames older than this (0 = never)")
	f.cameraWidth = fs.Int("camera-width", 1280, "capture width in pixels")
	f.cameraHeight = fs.Int("camera-height", 720, "capture height in pixels")
	f.cameraQuality = fs.Int("camera-quality", 85, "JPEG quality, 1..100")
	f.cameraWarmup = fs.Duration("camera-warmup", 2*time.Second, "camera warm-up before the shutter fires, for autofocus and exposure")
	f.cameraFocus = fs.String("camera-focus", "auto", "autofocus mode: auto, manual or continuous")
	f.cameraRotation = fs.Int("camera-rotation", 0, "rotate captures by 0 or 180 degrees")
	f.cameraLiveEvery = fs.Duration("camera-live-interval", 5*time.Second, "shortest gap between live-view stills, so an open browser tab cannot starve the sampling loop")
	f.cameraBackend = fs.String("camera-backend", "auto", "capture backend: auto, rpicam (Pi camera module) or usb (UVC webcam)")
	f.cameraDevice = fs.String("camera-device", "auto", "V4L2 device for the usb backend: auto finds the first USB camera, or name a node")
	return fs, f
}

// PrintHelp writes grouped, human-readable usage to w.
func PrintHelp(w io.Writer) {
	fs, _ := newFlagSet()

	fmt.Fprint(w, `Usage: plantpi [flags]

Monitors a Raspberry Pi plant setup: DHT12 air temperature/humidity, VEML7700
light level, AS7343 spectrum, up to four ADS1115 soil probes, a Pi camera
module and a WeMo grow-light plug. The dashboard is served at
http://<host>:8080/.

Flags accept either -name or --name. Durations use Go syntax, e.g. 30s, 5m, 1h.
`)

	groups := []struct {
		title string
		names []string
	}{
		{"General", []string{"addr", "demo", "demo-faults"}},
		{"Sensors", []string{"pin", "air", "i2c", "adc-addr"}},
		{"Soil probes", []string{"soil-names", "soil-dry", "soil-wet"}},
		{"Grow light", []string{"plug", "plug-kind", "plug-host"}},
		{"Camera and timelapse", []string{"camera", "camera-backend", "camera-device", "camera-dir", "camera-interval", "camera-keep", "camera-max-age", "camera-width", "camera-height", "camera-quality", "camera-warmup", "camera-focus", "camera-rotation", "camera-live-interval"}},
		{"Sampling intervals", []string{"dht-interval", "light-interval", "spectrum-interval", "soil-interval", "history-interval"}},
		{"Storage and logging", []string{"db", "log-file", "log-max-mb", "log-keep"}},
	}
	for _, group := range groups {
		fmt.Fprintf(w, "\n%s:\n", group.title)
		for _, name := range group.names {
			writeFlagHelp(w, fs.Lookup(name))
		}
	}

	fmt.Fprint(w, `
Examples:
  plantpi
  plantpi -soil-names "Basil,Mint" -soil-dry "2.68,2.60" -soil-wet "1.30,1.25"
  plantpi -demo -addr 127.0.0.1:8080 -db ""
  plantpi -camera-interval 1h -camera-dir /var/lib/plantpi/frames -camera-keep 5000
`)
}

// writeFlagHelp formats one flag like the standard library, but lets PrintHelp
// group related flags instead of listing them alphabetically.
func writeFlagHelp(w io.Writer, f *flag.Flag) {
	if f == nil {
		return
	}
	valueName, usage := flag.UnquoteUsage(f)
	if valueName == "" {
		fmt.Fprintf(w, "  -%s\n", f.Name)
	} else {
		fmt.Fprintf(w, "  -%s %s\n", f.Name, valueName)
	}
	fmt.Fprintf(w, "        %s", usage)
	if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" {
		fmt.Fprintf(w, " (default %s)", f.DefValue)
	}
	fmt.Fprintln(w)
}

// LoadConfig parses and validates flags. Help is returned as flag.ErrHelp so
// main can print the grouped usage text.
func LoadConfig(args []string) (Config, error) {
	fs, f := newFlagSet()

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Config{}, err
		}
		return Config{}, fmt.Errorf("flags: %w", err)
	}

	// -dht named a family this project has outgrown: the air sensor may now
	// be an I2C part that is not a DHT at all. The old spelling keeps
	// working rather than breaking anyone's unit file, but -air wins when
	// both are given, since that is the one the user reached for last.
	airFlag, airName := "air", *f.airSensor
	set := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	if set["dht"] && !set["air"] {
		airFlag, airName = "dht", *f.dhtType
	}

	adcAddr, err := strconv.ParseUint(*f.adcAddrText, 0, 8)
	if err != nil {
		return Config{}, fmt.Errorf("bad -adc-addr %q: %w", *f.adcAddrText, err)
	}
	soil, err := parseSoilConfig(*f.soilNames, *f.soilDry, *f.soilWet)
	if err != nil {
		return Config{}, fmt.Errorf("bad soil config: %w", err)
	}
	plugKind := strings.ToLower(strings.TrimSpace(*f.plugKind))
	if !validPlugKind(plugKind) {
		return Config{}, fmt.Errorf("bad -plug-kind %q (use %s)", *f.plugKind, strings.Join(plugKinds, " or "))
	}
	if plugKind != "wemo" && strings.TrimSpace(*f.plugHost) == "" {
		return Config{}, fmt.Errorf("-plug-kind %s needs -plug-host", plugKind)
	}

	// One source of truth for sensor names: the driver decides what it can
	// decode, and the flag cannot drift away from it.
	kind, err := sensors.NormalizeAirKind(airName)
	if err != nil {
		return Config{}, fmt.Errorf("bad -%s: %w", airFlag, err)
	}
	if *f.logFile != "" && (*f.logMaxMB < 1 || *f.logKeep < 1) {
		return Config{}, fmt.Errorf("log rotation needs -log-max-mb >= 1 and -log-keep >= 1")
	}
	focus := strings.ToLower(strings.TrimSpace(*f.cameraFocus))
	switch focus {
	case "auto", "manual", "continuous":
	default:
		return Config{}, fmt.Errorf("bad -camera-focus %q (use auto, manual or continuous)", *f.cameraFocus)
	}
	backend := strings.ToLower(strings.TrimSpace(*f.cameraBackend))
	switch backend {
	case "auto", "rpicam", "usb":
	default:
		return Config{}, fmt.Errorf("bad -camera-backend %q (use auto, rpicam or usb)", *f.cameraBackend)
	}
	if *f.cameraRotation != 0 && *f.cameraRotation != 180 {
		return Config{}, fmt.Errorf("bad -camera-rotation %d (use 0 or 180)", *f.cameraRotation)
	}
	if *f.cameraQuality < 1 || *f.cameraQuality > 100 {
		return Config{}, fmt.Errorf("bad -camera-quality %d (use 1..100)", *f.cameraQuality)
	}
	if *f.cameraWidth < 64 || *f.cameraHeight < 64 {
		return Config{}, fmt.Errorf("camera capture size must be at least 64x64")
	}
	if *f.camera && strings.TrimSpace(*f.cameraDir) == "" {
		return Config{}, fmt.Errorf("-camera-dir is required unless -camera=false")
	}

	cfg := Config{
		Addr:             *f.addr,
		Plug:             *f.plug,
		PlugKind:         plugKind,
		PlugHost:         *f.plugHost,
		Pin:              *f.pin,
		AirSensor:        kind,
		I2CBus:           *f.i2cBus,
		ADCAddr:          uint8(adcAddr),
		DHTInterval:      *f.dhtEvery,
		LightInterval:    *f.lightEvery,
		SpectrumInterval: *f.spectrumEvery,
		SoilInterval:     *f.soilEvery,
		HistoryInterval:  *f.historyEvery,
		DB:               *f.db,
		LogFile:          *f.logFile,
		LogMaxMB:         *f.logMaxMB,
		LogKeep:          *f.logKeep,
		Soil:             soil,
		Demo:             *f.demo,
		DemoFaults:       *f.demoFaults,

		Camera:          *f.camera,
		CameraDir:       *f.cameraDir,
		CameraInterval:  *f.cameraEvery,
		CameraKeep:      *f.cameraKeep,
		CameraMaxAge:    *f.cameraMaxAge,
		CameraWidth:     *f.cameraWidth,
		CameraHeight:    *f.cameraHeight,
		CameraQuality:   *f.cameraQuality,
		CameraWarmup:    *f.cameraWarmup,
		CameraFocus:     focus,
		CameraBackend:   backend,
		CameraDevice:    strings.TrimSpace(*f.cameraDevice),
		CameraRotation:  *f.cameraRotation,
		CameraLiveEvery: *f.cameraLiveEvery,
	}
	if cfg.Demo {
		// Keep the preview lively; real hardware uses the calmer defaults.
		for _, iv := range []*time.Duration{
			&cfg.DHTInterval, &cfg.LightInterval, &cfg.SpectrumInterval,
			&cfg.SoilInterval, &cfg.HistoryInterval, &cfg.CameraInterval,
		} {
			if *iv > 2*time.Second {
				*iv = 2 * time.Second
			}
		}
	}
	return cfg, nil
}
