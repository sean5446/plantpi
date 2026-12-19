package main

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"plantpi/internal/store"
)

type recordingSource struct {
	calls []sampleKind
}

func (r *recordingSource) Sample(_ *SensorSnapshot, _ time.Time, kinds sampleKind) {
	r.calls = append(r.calls, kinds)
}
func (r *recordingSource) Close() error { return nil }

func TestSampleOnlyDueDevices(t *testing.T) {
	src := &recordingSource{}
	sensor := NewSensor(src, nil)
	sensor.SetIntervals(Intervals{DHT: 2 * time.Second, Light: 4 * time.Second})
	sensor.SampleNow(sampleDHT)
	sensor.SampleNow(sampleDHT | sampleLight)

	if len(src.calls) != 2 || src.calls[0] != sampleDHT || src.calls[1] != sampleDHT|sampleLight {
		t.Errorf("source calls = %v, want DHT then DHT+light", src.calls)
	}
	if got := sensor.Intervals().DHT; got != 2*time.Second {
		t.Errorf("DHT interval = %v, want 2s", got)
	}
}

func TestSettingsFromForm(t *testing.T) {
	form := url.Values{
		"enabled": {"on"}, "on": {"06:30"}, "off": {"22:15"},
		"dht_m": {"2"}, "light_m": {"3"}, "spectrum_m": {"5"},
		"soil_m": {"10"}, "history_m": {"1"}, "camera_m": {"240"},
	}
	st, err := settingsFromForm(form)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || st.On != "06:30" || st.Off != "22:15" || st.DHT != 120 || st.History != 60 || st.Camera != 14400 {
		t.Errorf("unexpected settings: %+v", st)
	}
	// Below the one-minute floor the page refuses rather than rounding up:
	// silently sampling more slowly than asked would be worse than an error.
	form.Set("dht_m", "0")
	if _, err := settingsFromForm(form); err == nil {
		t.Error("a sub-minute interval was accepted")
	}
}

func TestLoadSettingsDefaults(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	defaults := Settings{On: "18:00", Off: "23:00", DHT: 60, Light: 60, Spectrum: 300, Soil: 300, History: 60, Camera: 900}
	if got := loadSettings(s, defaults, minIntervalSeconds); got != defaults {
		t.Errorf("unset settings = %+v, want defaults", got)
	}

	// Every interval here is at or above the floor, so this test stays about
	// round-tripping what was stored. Clamping has its own test below.
	want := Settings{Enabled: true, On: "06:00", Off: "22:00", DHT: 90, Light: 75, Spectrum: 300, Soil: 600, History: 120, Camera: 600}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(raw); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings(s, defaults, minIntervalSeconds); got != want {
		t.Errorf("loaded settings = %+v, want %+v", got, want)
	}

	// Older databases may omit fields; those should come from the defaults.
	// A database written before the camera existed has no camera_s at all, and
	// a zero there would fail validation and stop plantpi from starting.
	if err := s.SaveSettings([]byte(`{"on":"06:00"}`)); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(s, defaults, minIntervalSeconds)
	if got.On != "06:00" || got.Off != defaults.Off || got.DHT != defaults.DHT {
		t.Errorf("partial settings = %+v, want on=06:00 and other fields from defaults", got)
	}
	if got.Camera != defaults.Camera {
		t.Errorf("camera interval = %d, want the default %d", got.Camera, defaults.Camera)
	}
	if err := got.Validate(minIntervalSeconds); err != nil {
		t.Errorf("settings from a pre-camera database do not validate: %v", err)
	}
}

func TestSettingsApply(t *testing.T) {
	src := &recordingSource{}
	sensor := NewSensor(src, nil)
	plug := NewPlugController(NewDemoPlugDriver(), "Demo WeMo Switch")
	timer := NewTimer(plug)
	settings := newSettingsManager(Settings{
		On: "18:00", Off: "23:00", DHT: 60, Light: 60, Spectrum: 300, Soil: 300, History: 60, Camera: 900,
	}, nil, sensor, timer, nil)

	want := Settings{
		Enabled: true, On: "06:00", Off: "22:00",
		DHT: 120, Light: 60, Spectrum: 300, Soil: 600, History: 120, Camera: 600,
	}
	if err := settings.Apply(want); err != nil {
		t.Fatal(err)
	}
	if got := settings.Get(); got != want {
		t.Errorf("stored settings = %+v, want %+v", got, want)
	}
	if got := sensor.Intervals().DHT; got != 2*time.Minute {
		t.Errorf("sensor interval = %v, want 2m", got)
	}
	if got := timer.Snapshot().On; got != "06:00" {
		t.Errorf("timer on time = %q, want 06:00", got)
	}
	select {
	case <-settings.Changed():
	default:
		t.Error("Apply did not signal the history saver")
	}
}

func TestIntervalMinutesRoundsUpAndNeverReturnsZero(t *testing.T) {
	for _, c := range []struct {
		seconds, want int
	}{
		{60, 1}, {120, 2}, {300, 5}, {14400, 240},
		{2, 1},  // demo mode's sub-minute interval still shows a usable value
		{90, 2}, // rounds up: never claim to sample faster than it does
		{0, 1},
	} {
		if got := intervalMinutes(c.seconds); got != c.want {
			t.Errorf("intervalMinutes(%d) = %d, want %d", c.seconds, got, c.want)
		}
	}
}

// The point of the whole change: 14400 is unreadable, 240 minutes is better,
// and "4 hours" beside it is what you actually reason about.
func TestHumanIntervalGlossesOnlyTheLongOnes(t *testing.T) {
	for _, c := range []struct {
		seconds int
		want    string
	}{
		{60, ""}, {300, ""}, {3540, ""},
		{3600, "1 hour"},
		{5400, "1 hour 30 min"},
		{14400, "4 hours"},
		{86400, "24 hours"},
	} {
		if got := humanInterval(c.seconds); got != c.want {
			t.Errorf("humanInterval(%d) = %q, want %q", c.seconds, got, c.want)
		}
	}
}

func TestSettingsFromFormConvertsMinutesToSeconds(t *testing.T) {
	form := url.Values{
		"on": {"05:00"}, "off": {"17:00"},
		"dht_m": {"1"}, "light_m": {"1"}, "spectrum_m": {"5"},
		"soil_m": {"5"}, "history_m": {"1"}, "camera_m": {"240"},
	}
	st, err := settingsFromForm(form)
	if err != nil {
		t.Fatal(err)
	}
	if st.DHT != 60 || st.Spectrum != 300 || st.Camera != 14400 {
		t.Errorf("minutes were not converted to seconds: %+v", st)
	}
}

// A flag faster than the floor must not leave the page describing a cadence
// the sampler is not using.
func TestDefaultSettingsClampsFastFlagsOutsideDemo(t *testing.T) {
	cfg := Config{DHTInterval: 10 * time.Second, LightInterval: time.Minute,
		SpectrumInterval: 5 * time.Minute, SoilInterval: 5 * time.Minute,
		HistoryInterval: time.Minute, CameraInterval: 4 * time.Hour}
	if got := defaultSettings(cfg).DHT; got != 60 {
		t.Errorf("DHT = %d, want it clamped to 60", got)
	}

	cfg.Demo = true
	if got := defaultSettings(cfg).DHT; got != 10 {
		t.Errorf("demo DHT = %d, want the fast flag kept at 10", got)
	}
}

// A stored interval below the floor is clamped on load, not rejected. It was
// written by an older build or a demo instance, and refusing it here would
// mean the service will not start after the upgrade that introduced the
// floor -- the one failure mode a sampling interval should never cause.
func TestLoadSettingsClampsStoredIntervalsInsteadOfRefusingThem(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "clamp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defaults := Settings{On: "05:00", Off: "17:00", DHT: 60, Light: 60, Spectrum: 300, Soil: 300, History: 60, Camera: 14400}

	raw, err := json.Marshal(Settings{On: "05:00", Off: "17:00",
		DHT: 2, Light: 2, Spectrum: 2, Soil: 2, History: 2, Camera: 99999999})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(raw); err != nil {
		t.Fatal(err)
	}

	got := loadSettings(s, defaults, minIntervalSeconds)
	if got.DHT != minIntervalSeconds || got.Soil != minIntervalSeconds {
		t.Errorf("fast intervals not raised to the floor: %+v", got)
	}
	if got.Camera != maxIntervalSeconds {
		t.Errorf("camera interval = %d, want it capped at %d", got.Camera, maxIntervalSeconds)
	}
	if err := got.Validate(minIntervalSeconds); err != nil {
		t.Errorf("loaded settings still fail validation, so the service would not start: %v", err)
	}
}
