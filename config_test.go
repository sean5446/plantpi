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
	if cfg.Addr != ":8080" || cfg.Plug != "WeMo Switch" || cfg.Pin != "GPIO4" || cfg.DHTType != "dht12" {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if cfg.ADCAddr != 0x48 || cfg.DHTInterval != time.Minute ||
		cfg.LightInterval != time.Minute || cfg.SpectrumInterval != 5*time.Minute ||
		cfg.SoilInterval != 5*time.Minute || cfg.HistoryInterval != time.Minute ||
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
		{"-dht", "dht22"},
		{"-soil-names", "a,b,c,d,e"},
		{"-not-a-flag"},
	} {
		if _, err := LoadConfig(args); err == nil {
			t.Errorf("LoadConfig(%v) unexpectedly succeeded", args)
		}
	}
}
