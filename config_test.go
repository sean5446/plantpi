package main

import (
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
