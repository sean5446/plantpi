package store

import (
	"database/sql"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plantpi/internal/sensors"
)

func f64(v float64) *float64 { return &v }

func u16(v uint16) *uint16 { return &v }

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
		TemperatureF: f64(71.8),
		HumidityPct:  f64(42.5),
		Lux:          f64(900),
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
		TemperatureF: f64(71.8),
		HumidityPct:  f64(42.5),
		Lux:          f64(900),
		WhiteCount:   u16(700),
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
			TemperatureF: f64(temp),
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

// A missing temperature must not be averaged in as a zero. Before the fix the
// hourly mean divided every sum by the row count, so one gap in an hour of
// readings pulled the whole hour down.
func TestRollupAveragesOnlyTheReadingsItHas(t *testing.T) {
	s := openTestStore(t)

	base := time.Now().UTC()
	bucket := base.Unix() - base.Unix()%hourSeconds
	readings := []Reading{
		{Time: time.Unix(bucket+60, 0), TemperatureF: f64(70), Status: "ok"},
		{Time: time.Unix(bucket+120, 0), TemperatureF: f64(80), Status: "ok"},
		// The air sensor has not answered: no temperature to record.
		{Time: time.Unix(bucket+180, 0), Status: "connecting"},
	}
	for _, reading := range readings {
		if err := s.Save(reading); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.rollupHour(bucket); err != nil {
		t.Fatal(err)
	}

	var tempAvg sql.NullFloat64
	var samples int
	if err := s.db.QueryRow(`SELECT temp_f, samples FROM hourly WHERE ts = ?`, bucket).
		Scan(&tempAvg, &samples); err != nil {
		t.Fatal(err)
	}
	if !tempAvg.Valid || tempAvg.Float64 != 75 {
		t.Errorf("hourly temp = %v, want the mean of the two real readings, 75", tempAvg)
	}
	if samples != 3 {
		t.Errorf("samples = %d, want 3: the row count still counts every reading", samples)
	}
}

// An hour with no temperature at all stores NULL, not zero, so the chart shows
// a gap and the summary leaves it out.
func TestRollupStoresNullWhenAnHourHasNoReading(t *testing.T) {
	s := openTestStore(t)

	base := time.Now().UTC()
	bucket := base.Unix() - base.Unix()%hourSeconds
	if err := s.Save(Reading{Time: time.Unix(bucket+60, 0), Status: "connecting"}); err != nil {
		t.Fatal(err)
	}
	if err := s.rollupHour(bucket); err != nil {
		t.Fatal(err)
	}

	var tempAvg sql.NullFloat64
	if err := s.db.QueryRow(`SELECT temp_f FROM hourly WHERE ts = ?`, bucket).Scan(&tempAvg); err != nil {
		t.Fatal(err)
	}
	if tempAvg.Valid {
		t.Errorf("hourly temp = %v, want NULL for an hour with no reading", tempAvg.Float64)
	}
}

// VPD is derived at read time, so it must appear for a reading that carries
// both halves and stay absent for one that does not -- a row with a
// temperature but no humidity cannot yield a deficit, and inventing one from
// a half-failed sensor is exactly the kind of plausible wrong number the
// nullable columns exist to prevent.
func TestSeriesDerivesVPDOnlyWhenBothHalvesAreThere(t *testing.T) {
	s := openTestStore(t)
	now := time.Now()
	if err := s.Save(Reading{Time: now.Add(-2 * time.Minute), TemperatureF: f64(76.3), HumidityPct: f64(47.2)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Reading{Time: now.Add(-time.Minute), TemperatureF: f64(76.3)}); err != nil {
		t.Fatal(err)
	}

	points, err := s.Series("vpd", now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 {
		t.Fatalf("got %d VPD points, want 1 (the reading missing humidity must not produce one)", len(points))
	}
	if got := points[0].Value; math.Abs(got-1.634) > 0.01 {
		t.Errorf("VPD = %.3f kPa, want about 1.63", got)
	}
}

// The database sits on an SD card taking a write a minute, and the default
// rollback journal creates, fsyncs and deletes a journal file on every
// single commit. Measured on the Pi that was about 500 MB of card writes a
// day. WAL is not a preference here; it is the difference between a card
// that lasts and one that does not.
func TestStoreUsesWALSoTheCardSurvives(t *testing.T) {
	s := openTestStore(t)
	for _, c := range []struct{ pragma, want string }{
		{"journal_mode", "wal"},
		{"synchronous", "1"}, // NORMAL
	} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + c.pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if !strings.EqualFold(got, c.want) {
			t.Errorf("%s = %q, want %q", c.pragma, got, c.want)
		}
	}
}

// synchronous is a per-connection setting, so it has to come from the DSN:
// applied once over an open handle it reverts to FULL as soon as
// database/sql opens a replacement connection, silently undoing the change
// that keeps the card alive.
func TestDSNCarriesTheWriteSettings(t *testing.T) {
	got := dsn("/home/pi/plantpi/data/plantpi.db")
	for _, want := range []string{"journal_mode(WAL)", "synchronous(NORMAL)", "busy_timeout(5000)"} {
		if !strings.Contains(got, want) {
			t.Errorf("dsn is missing %s: %s", want, got)
		}
	}
	// A path that already carries its own parameters is left as it is,
	// rather than having a second ? appended to it.
	custom := "file:/tmp/x.db?_pragma=journal_mode(DELETE)"
	if dsn(custom) != custom {
		t.Errorf("dsn rewrote a path that already had parameters: %s", dsn(custom))
	}
}
