package store

import (
	"path/filepath"
	"testing"
	"time"

	"plantpi/internal/sensors"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestNilStoreIsSafe(t *testing.T) {
	var s *Store
	if err := s.Save(Reading{}); err != nil {
		t.Errorf("nil store Save: %v", err)
	}
	if err := s.SaveSettings([]byte(`{}`)); err != nil {
		t.Errorf("nil store SaveSettings: %v", err)
	}
	if _, ok, err := s.LoadSettings(); err != nil || ok {
		t.Errorf("nil store LoadSettings = %v, %v", ok, err)
	}
	if _, err := s.Series("temp", time.Now().Add(-time.Hour)); err != nil {
		t.Errorf("nil store Series: %v", err)
	}
}

func TestStoreSeries(t *testing.T) {
	s := openTestStore(t)
	reading := Reading{
		Time:         time.Now(),
		TemperatureF: 71.8,
		HumidityPct:  42.5,
		Lux:          900,
		Channels:     make([]uint16, len(sensors.AS7343ChannelNames)),
		Soil:         []Soil{{Name: "Plant A", Percent: 31}},
		LightOn:      true,
		Status:       "ok",
	}
	reading.Channels[0] = 612
	if err := s.Save(reading); err != nil {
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
		{"spectrum:" + sensors.AS7343ChannelNames[0], 612},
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

func TestSeriesBatchMatchesSeries(t *testing.T) {
	s := openTestStore(t)
	reading := Reading{
		Time:         time.Now(),
		TemperatureF: 71.8,
		HumidityPct:  42.5,
		Lux:          900,
		WhiteCount:   700,
		Channels:     make([]uint16, len(sensors.AS7343ChannelNames)),
		Soil:         []Soil{{Name: "Plant A", Percent: 31}},
		LightOn:      true,
	}
	reading.Channels[0] = 612
	if err := s.Save(reading); err != nil {
		t.Fatal(err)
	}

	metrics := []string{
		"temp", "humidity", "lux", "white", "light",
		"spectrum:" + sensors.AS7343ChannelNames[0],
		"soil:Plant A",
	}
	since := time.Now().Add(-time.Hour)
	batch, err := s.SeriesBatch(metrics, since)
	if err != nil {
		t.Fatal(err)
	}
	for _, metric := range metrics {
		want, err := s.Series(metric, since)
		if err != nil {
			t.Fatal(err)
		}
		got := batch[metric]
		if len(got) != len(want) {
			t.Errorf("%s: batch has %d points, Series has %d", metric, len(got), len(want))
			continue
		}
		for i := range got {
			if !got[i].Time.Equal(want[i].Time) || got[i].Value != want[i].Value {
				t.Errorf("%s point %d = %+v, want %+v", metric, i, got[i], want[i])
			}
		}
	}
	if _, err := s.SeriesBatch([]string{"bogus"}, since); err == nil {
		t.Error("SeriesBatch accepted an unknown metric")
	}
}

func TestStoreRollsUpAndPrunes(t *testing.T) {
	s := openTestStore(t)

	base := time.Now().UTC().Add(-48 * time.Hour)
	bucket := base.Unix() - base.Unix()%hourSeconds
	makeReading := func(temp, wet float64, light bool) Reading {
		return Reading{
			TemperatureF: temp,
			Channels:     make([]uint16, len(sensors.AS7343ChannelNames)),
			Soil:         []Soil{{Name: "Plant A", Percent: wet}},
			LightOn:      light,
			Status:       "ok",
		}
	}
	for i, reading := range []Reading{makeReading(70, 30, true), makeReading(80, 50, false)} {
		reading.Time = time.Unix(bucket+int64(i)*600, 0)
		if err := s.Save(reading); err != nil {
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
	if _, ok, err := s.LoadSettings(); err != nil || ok {
		t.Fatalf("empty store returned settings: ok=%v err=%v", ok, err)
	}
	want := []byte(`{"enabled":true,"on":"06:00"}`)
	if err := s.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("saved settings were not found")
	}
	if string(got) != string(want) {
		t.Errorf("settings = %s, want %s", got, want)
	}
}
