package main

import (
	"strings"
	"testing"
)

func TestBuildSpectrumBands(t *testing.T) {
	index := make(map[string]int, len(as7343ChannelNames))
	for i, name := range as7343ChannelNames {
		index[name] = i
	}
	channels := make([]uint16, len(as7343ChannelNames))
	set := func(name string, value uint16) {
		channels[index[name]] = value
	}
	for _, name := range spectralBands[0].Channels {
		set(name, 100)
	}
	for _, name := range spectralBands[1].Channels {
		set(name, 50)
	}
	for _, name := range spectralBands[2].Channels {
		set(name, 200)
	}
	set("F8 745nm", 20)
	set("NIR 855nm", 10)

	summary := buildSpectrumBands(channels)
	if len(summary.Bands) != len(spectralBands) {
		t.Fatalf("got %d bands, want %d", len(summary.Bands), len(spectralBands))
	}
	want := map[string]float64{
		"blue": 400, "green": 150, "red": 600, "far-red": 20, "nir": 10,
	}
	for _, band := range summary.Bands {
		if band.Value != want[band.Key] {
			t.Errorf("band %s = %v, want %v", band.Key, band.Value, want[band.Key])
		}
	}
	if summary.Peak != 600 {
		t.Errorf("peak = %v, want 600", summary.Peak)
	}
	if summary.Total != 1180 {
		t.Errorf("total = %v, want 1180", summary.Total)
	}
	if summary.PARShare < 97 || summary.PARShare > 98 {
		t.Errorf("PAR share = %v, want about 97.5", summary.PARShare)
	}
	blue := summary.Bands[0]
	if blue.Percent < 66 || blue.Percent > 67 {
		t.Errorf("blue relative = %v, want about 66.7", blue.Percent)
	}
	if blue.Share < 33 || blue.Share > 35 {
		t.Errorf("blue share = %v, want about 33.9", blue.Share)
	}
	if !blue.HumanVisible || blue.Role == "" {
		t.Errorf("blue band metadata = %+v", blue)
	}
	note := summary.Note()
	for _, want := range []string{"of the measured light", "photosynthesis", "Human vision", "NIR", "not calibrated PAR/PPFD"} {
		if !strings.Contains(note, want) {
			t.Errorf("spectrum note %q missing %q", note, want)
		}
	}
}

func TestSpectrumBandMetrics(t *testing.T) {
	metrics := spectralBands[0].metrics()
	if len(metrics) != len(spectralBands[0].Channels) {
		t.Fatalf("got %d metrics, want %d", len(metrics), len(spectralBands[0].Channels))
	}
	for i, metric := range metrics {
		if metric != "spectrum:"+spectralBands[0].Channels[i] {
			t.Errorf("metric %d = %q", i, metric)
		}
	}
}
