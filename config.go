package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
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
	DHTType          string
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
}

// configFlags holds the raw flag values before they are validated into Config.
type configFlags struct {
	addr          *string
	plug          *string
	plugKind      *string
	plugHost      *string
	pin           *string
	dhtType       *string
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
	f.pin = fs.String("pin", "GPIO4", "DHT data GPIO name (physical pin 7 on a 40-pin Pi)")
	f.dhtType = fs.String("dht", "dht12", "DHT sensor type: dht12 or dht11")
	f.i2cBus = fs.String("i2c", "", "I2C bus name or number (empty = first available, usually /dev/i2c-1)")
	f.adcAddrText = fs.String("adc-addr", "0x48", "ADS1115 I2C address for the soil probes (0x48 when ADDR is tied to GND)")
	f.dhtEvery = fs.Duration("dht-interval", time.Minute, "how often to read air temperature/humidity")
	f.lightEvery = fs.Duration("light-interval", time.Minute, "how often to read the VEML7700 light level")
	f.spectrumEvery = fs.Duration("spectrum-interval", 5*time.Minute, "how often to read the AS7343 spectrum")
	f.soilEvery = fs.Duration("soil-interval", 5*time.Minute, "how often to read the soil probes")
	f.historyEvery = fs.Duration("history-interval", time.Minute, "how often to write a history row")
	f.db = fs.String("db", "plantpi.db", "SQLite settings/history file (empty disables persistence)")
	f.logFile = fs.String("log-file", "plantpi.log", "log file (empty disables file logging)")
	f.logMaxMB = fs.Int("log-max-mb", 1, "rotate the log file after this many MiB")
	f.logKeep = fs.Int("log-keep", 3, "number of rotated log files to keep")
	f.soilNames = fs.String("soil-names", "soil1,soil2,soil3,soil4", "comma-separated probe names, one per ADS1115 input AIN0..AIN3")
	f.soilDry = fs.String("soil-dry", "", "comma-separated dry-soil voltages, one per probe (default 0.0)")
	f.soilWet = fs.String("soil-wet", "", "comma-separated wet-soil voltages, one per probe (default 3.0)")
	f.demo = fs.Bool("demo", false, "use simulated sensors and plug (safe local preview, no hardware)")
	f.demoFaults = fs.Bool("demo-faults", true, "in demo mode, show an example disconnected and stale probe")
	return fs, f
}

// PrintHelp writes grouped, human-readable usage to w.
func PrintHelp(w io.Writer) {
	fs, _ := newFlagSet()

	fmt.Fprint(w, `Usage: plantpi [flags]

Monitors a Raspberry Pi plant setup: DHT12 air temperature/humidity, VEML7700
light level, AS7343 spectrum, up to four ADS1115 soil probes, and a WeMo
grow-light plug. The dashboard is served at http://<host>:8080/.

Flags accept either -name or --name. Durations use Go syntax, e.g. 30s, 5m, 1h.
`)

	groups := []struct {
		title string
		names []string
	}{
		{"General", []string{"addr", "demo", "demo-faults"}},
		{"Sensors", []string{"pin", "dht", "i2c", "adc-addr"}},
		{"Soil probes", []string{"soil-names", "soil-dry", "soil-wet"}},
		{"Grow light", []string{"plug", "plug-kind", "plug-host"}},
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

	kind := strings.ToLower(strings.TrimSpace(*f.dhtType))
	if kind != "dht12" && kind != "dht11" {
		return Config{}, fmt.Errorf("bad -dht %q (use dht12 or dht11)", *f.dhtType)
	}
	if *f.logFile != "" && (*f.logMaxMB < 1 || *f.logKeep < 1) {
		return Config{}, fmt.Errorf("log rotation needs -log-max-mb >= 1 and -log-keep >= 1")
	}

	cfg := Config{
		Addr:             *f.addr,
		Plug:             *f.plug,
		PlugKind:         plugKind,
		PlugHost:         *f.plugHost,
		Pin:              *f.pin,
		DHTType:          kind,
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
	}
	if cfg.Demo {
		// Keep the preview lively; real hardware uses the calmer defaults.
		for _, iv := range []*time.Duration{
			&cfg.DHTInterval, &cfg.LightInterval, &cfg.SpectrumInterval,
			&cfg.SoilInterval, &cfg.HistoryInterval,
		} {
			if *iv > 2*time.Second {
				*iv = 2 * time.Second
			}
		}
	}
	return cfg, nil
}
