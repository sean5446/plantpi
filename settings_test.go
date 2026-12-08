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
		"dht_s": {"90"}, "light_s": {"45"}, "spectrum_s": {"300"},
		"soil_s": {"600"}, "history_s": {"120"}, "camera_s": {"900"},
	}
	st, err := settingsFromForm(form)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || st.On != "06:30" || st.Off != "22:15" || st.DHT != 90 || st.History != 120 || st.Camera != 900 {
		t.Errorf("unexpected settings: %+v", st)
	}
	form.Set("dht_s", "1")
	if _, err := settingsFromForm(form); err == nil {
		t.Error("1-second DHT interval was accepted")
	}
}

func TestLoadSettingsDefaults(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	defaults := Settings{On: "18:00", Off: "23:00", DHT: 60, Light: 60, Spectrum: 300, Soil: 300, History: 60, Camera: 900}
	if got := loadSettings(s, defaults); got != defaults {
		t.Errorf("unset settings = %+v, want defaults", got)
	}

	want := Settings{Enabled: true, On: "06:00", Off: "22:00", DHT: 90, Light: 45, Spectrum: 300, Soil: 600, History: 120, Camera: 600}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(raw); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings(s, defaults); got != want {
		t.Errorf("loaded settings = %+v, want %+v", got, want)
	}

	// Older databases may omit fields; those should come from the defaults.
	// A database written before the camera existed has no camera_s at all, and
	// a zero there would fail validation and stop plantpi from starting.
	if err := s.SaveSettings([]byte(`{"on":"06:00"}`)); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(s, defaults)
	if got.On != "06:00" || got.Off != defaults.Off || got.DHT != defaults.DHT {
		t.Errorf("partial settings = %+v, want on=06:00 and other fields from defaults", got)
	}
	if got.Camera != defaults.Camera {
		t.Errorf("camera interval = %d, want the default %d", got.Camera, defaults.Camera)
	}
	if err := got.Validate(); err != nil {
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
		DHT: 90, Light: 45, Spectrum: 300, Soil: 600, History: 120, Camera: 600,
	}
	if err := settings.Apply(want); err != nil {
		t.Fatal(err)
	}
	if got := settings.Get(); got != want {
		t.Errorf("stored settings = %+v, want %+v", got, want)
	}
	if got := sensor.Intervals().DHT; got != 90*time.Second {
		t.Errorf("sensor interval = %v, want 90s", got)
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
