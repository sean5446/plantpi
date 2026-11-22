package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreSeries(t *testing.T) {
	soil, err := parseSoilConfig("Plant A", "", "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := openStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	snap := initialSensorSnapshot(soil)
	snap.TemperatureF = 71.8
	snap.HumidityPct = 42.5
	snap.Lux = 900
	snap.Channels = make([]uint16, len(as7343ChannelNames))
	snap.Channels[0] = 612
	snap.Soil[0].Percent = 31
	if err := s.Save(snap, PlugSnapshot{On: true, OK: true}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		metric string
		want   float64
	}{
		{"temp", 71.8},
		{"humidity", 42.5},
		{"lux", 900},
		{"light", 1},
		{"spectrum:" + as7343ChannelNames[0], 612},
		{"soil:Plant A", 31},
	} {
		points, err := s.Series(tc.metric, time.Now().Add(-time.Hour))
		if err != nil {
			t.Errorf("%s: %v", tc.metric, err)
			continue
		}
		if len(points) != 1 || points[0].Value != tc.want {
			t.Errorf("%s: got %v, want one point with %v", tc.metric, points, tc.want)
		}
	}
}
