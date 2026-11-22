package main

import (
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *store {
	t.Helper()
	s, err := openStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestNilStoreIsSafe(t *testing.T) {
	var s *store
	if err := s.Save(initialSensorSnapshot(nil), PlugSnapshot{}); err != nil {
		t.Errorf("nil store Save: %v", err)
	}
	if err := s.SaveSettings(Settings{DHT: 60}); err != nil {
		t.Errorf("nil store SaveSettings: %v", err)
	}
	if got := s.LoadSettings(Settings{DHT: 60}); got.DHT != 60 {
		t.Errorf("nil store LoadSettings = %+v", got)
	}
	if _, err := s.Series("temp", time.Now().Add(-time.Hour)); err != nil {
		t.Errorf("nil store Series: %v", err)
	}
}

func TestStoreSeries(t *testing.T) {
	soil, err := parseSoilConfig("Plant A", "", "")
	if err != nil {
		t.Fatal(err)
	}
	s := openTestStore(t)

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

func TestStoreRollsUpAndPrunes(t *testing.T) {
	soil, err := parseSoilConfig("Plant A", "", "")
	if err != nil {
		t.Fatal(err)
	}
	s := openTestStore(t)

	base := time.Now().UTC().Add(-48 * time.Hour)
	bucket := base.Unix() - base.Unix()%hourSeconds
	makeSnap := func(temp float64, wet float64) SensorSnapshot {
		snap := initialSensorSnapshot(soil)
		snap.TemperatureF = temp
		snap.Channels = make([]uint16, len(as7343ChannelNames))
		snap.Channels[0] = 100
		snap.Soil[0].Percent = wet
		return snap
	}
	for i, snap := range []SensorSnapshot{makeSnap(70, 30), makeSnap(80, 50)} {
		at := time.Unix(bucket+int64(i)*600, 0)
		if err := s.insertReading(at, snap, PlugSnapshot{On: i == 0}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.rollupHour(bucket); err != nil {
		t.Fatal(err)
	}
	if err := s.prune(time.Now()); err != nil {
		t.Fatal(err)
	}

	var rawRows int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM readings`).Scan(&rawRows); err != nil {
		t.Fatal(err)
	}
	if rawRows != 0 {
		t.Errorf("old raw rows were not pruned: %d left", rawRows)
	}

	var tempAvg, lightAvg float64
	var samples int
	if err := s.db.QueryRow(`SELECT temp_f, light_on, samples FROM hourly WHERE ts = ?`, bucket).
		Scan(&tempAvg, &lightAvg, &samples); err != nil {
		t.Fatal(err)
	}
	if tempAvg != 75 || samples != 2 {
		t.Errorf("hourly row = temp %v, samples %d; want 75, 2", tempAvg, samples)
	}
	if lightAvg != 0.5 {
		t.Errorf("hourly light duty = %v, want 0.5", lightAvg)
	}

	points, err := s.Series("temp", time.Now().Add(-72*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 || points[0].Value != 75 {
		t.Errorf("older temp series = %v, want one point at 75", points)
	}
	soilPoints, err := s.Series("soil:Plant A", time.Now().Add(-72*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(soilPoints) != 1 || soilPoints[0].Value != 40 {
		t.Errorf("older soil series = %v, want one point at 40", soilPoints)
	}
}

func TestStoreSettings(t *testing.T) {
	s := openTestStore(t)
	defaults := Settings{On: "18:00", Off: "23:00", DHT: 60, Light: 60, Spectrum: 300, Soil: 300, History: 60}
	if got := s.LoadSettings(defaults); got != defaults {
		t.Errorf("unset settings = %+v, want defaults", got)
	}
	want := Settings{Enabled: true, On: "06:00", Off: "22:00", DHT: 90, Light: 45, Spectrum: 300, Soil: 600, History: 120}
	if err := s.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadSettings(defaults); got != want {
		t.Errorf("loaded settings = %+v, want %+v", got, want)
	}
}
