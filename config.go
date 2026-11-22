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

// LoadConfig parses and validates flags. Help is returned as flag.ErrHelp so
// main can exit quietly instead of treating it as a failure.
func LoadConfig(args []string) (Config, error) {
	fs := flag.NewFlagSet("plantpi", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the caller reports errors once, consistently

	addr := fs.String("addr", ":8080", "HTTP listen address")
	plug := fs.String("plug", "WeMo Switch", "WeMo friendly name to discover")
	plugHost := fs.String("plug-host", "", "WeMo host/IP instead of SSDP discovery")
	pin := fs.String("pin", "GPIO4", "DHT data pin (physical pin 7 on a Pi)")
	dhtType := fs.String("dht", "dht12", "DHT sensor type: dht12 (default) or dht11")
	i2cBus := fs.String("i2c", "", "I2C bus for the light/ADC sensors (empty = first available)")
	adcAddrText := fs.String("adc-addr", "0x48", "I2C address of the ADS1115 for the soil probes")
	dhtEvery := fs.Duration("dht-interval", time.Minute, "air temperature/humidity sampling interval")
	lightEvery := fs.Duration("light-interval", time.Minute, "light level sampling interval")
	spectrumEvery := fs.Duration("spectrum-interval", 5*time.Minute, "spectrum sampling interval")
	soilEvery := fs.Duration("soil-interval", 5*time.Minute, "soil moisture sampling interval")
	historyEvery := fs.Duration("history-interval", time.Minute, "history row interval")
	db := fs.String("db", "plantpi.db", "SQLite history file (empty disables logging)")
	logFile := fs.String("log-file", "plantpi.log", "log file (empty disables file logging)")
	logMaxMB := fs.Int("log-max-mb", 1, "rotate the log file after this many MiB")
	logKeep := fs.Int("log-keep", 3, "number of rotated log files to keep")
	soilNames := fs.String("soil-names", "soil1,soil2,soil3,soil4", "comma-separated probe names (AIN0..AIN3)")
	soilDry := fs.String("soil-dry", "", "comma-separated dry voltages, one per probe")
	soilWet := fs.String("soil-wet", "", "comma-separated wet voltages, one per probe")
	demo := fs.Bool("demo", false, "use simulated sensors and plug (safe local preview)")
	demoFaults := fs.Bool("demo-faults", true, "in demo mode, show an example disconnected and stale probe")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Config{}, err
		}
		return Config{}, fmt.Errorf("flags: %w", err)
	}

	adcAddr, err := strconv.ParseUint(*adcAddrText, 0, 8)
	if err != nil {
		return Config{}, fmt.Errorf("bad -adc-addr %q: %w", *adcAddrText, err)
	}
	soil, err := parseSoilConfig(*soilNames, *soilDry, *soilWet)
	if err != nil {
		return Config{}, fmt.Errorf("bad soil config: %w", err)
	}
	kind := strings.ToLower(strings.TrimSpace(*dhtType))
	if kind != "dht12" && kind != "dht11" {
		return Config{}, fmt.Errorf("bad -dht %q (use dht12 or dht11)", *dhtType)
	}
	if *logFile != "" && (*logMaxMB < 1 || *logKeep < 1) {
		return Config{}, fmt.Errorf("log rotation needs -log-max-mb >= 1 and -log-keep >= 1")
	}

	cfg := Config{
		Addr:             *addr,
		Plug:             *plug,
		PlugHost:         *plugHost,
		Pin:              *pin,
		DHTType:          kind,
		I2CBus:           *i2cBus,
		ADCAddr:          uint8(adcAddr),
		DHTInterval:      *dhtEvery,
		LightInterval:    *lightEvery,
		SpectrumInterval: *spectrumEvery,
		SoilInterval:     *soilEvery,
		HistoryInterval:  *historyEvery,
		DB:               *db,
		LogFile:          *logFile,
		LogMaxMB:         *logMaxMB,
		LogKeep:          *logKeep,
		Soil:             soil,
		Demo:             *demo,
		DemoFaults:       *demoFaults,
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
