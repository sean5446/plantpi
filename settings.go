package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"sync"
	"time"

	"plantpi/internal/camera"
	"plantpi/internal/store"
)

// Settings are the user-editable values. Flags provide first-run defaults;
// /settings changes them at runtime and SQLite keeps them across restarts.
type Settings struct {
	Enabled  bool   `json:"enabled"`
	On       string `json:"on"`
	Off      string `json:"off"`
	DHT      int    `json:"dht_s"`
	Light    int    `json:"light_s"`
	Spectrum int    `json:"spectrum_s"`
	Soil     int    `json:"soil_s"`
	History  int    `json:"history_s"`
	Camera   int    `json:"camera_s"`
}

func defaultSettings(cfg Config) Settings {
	seconds := func(d time.Duration) int {
		v := int(d / time.Second)
		if v < 2 {
			v = 2
		}
		return v
	}
	return Settings{
		On:       "18:00",
		Off:      "23:00",
		DHT:      seconds(cfg.DHTInterval),
		Light:    seconds(cfg.LightInterval),
		Spectrum: seconds(cfg.SpectrumInterval),
		Soil:     seconds(cfg.SoilInterval),
		History:  seconds(cfg.HistoryInterval),
		Camera:   seconds(cfg.CameraInterval),
	}
}

func (st Settings) Validate() error {
	if _, err := parseClock(st.On); err != nil {
		return fmt.Errorf("lights on: %w", err)
	}
	if _, err := parseClock(st.Off); err != nil {
		return fmt.Errorf("lights off: %w", err)
	}
	for name, seconds := range map[string]int{
		"air sensor": st.DHT, "light sensor": st.Light, "spectrum": st.Spectrum,
		"soil": st.Soil, "history": st.History, "camera": st.Camera,
	} {
		if seconds < 2 || seconds > 86400 {
			return fmt.Errorf("%s interval must be 2..86400 seconds", name)
		}
	}
	return nil
}

func (st Settings) intervals() Intervals {
	return Intervals{
		DHT:      time.Duration(st.DHT) * time.Second,
		Light:    time.Duration(st.Light) * time.Second,
		Spectrum: time.Duration(st.Spectrum) * time.Second,
		Soil:     time.Duration(st.Soil) * time.Second,
	}
}

func (st Settings) historyInterval() time.Duration {
	return time.Duration(st.History) * time.Second
}

func (st Settings) cameraInterval() time.Duration {
	return time.Duration(st.Camera) * time.Second
}

// settingsFromForm parses the /settings form. Missing or malformed numbers are
// errors rather than silently reverting to defaults.
func settingsFromForm(form url.Values) (Settings, error) {
	st := Settings{
		Enabled: form.Get("enabled") == "on",
		On:      form.Get("on"),
		Off:     form.Get("off"),
	}
	for _, field := range []struct {
		name string
		dest *int
	}{
		{"dht_s", &st.DHT}, {"light_s", &st.Light}, {"spectrum_s", &st.Spectrum},
		{"soil_s", &st.Soil}, {"history_s", &st.History},
		{"camera_s", &st.Camera},
	} {
		value, err := strconv.Atoi(form.Get(field.name))
		if err != nil {
			return Settings{}, fmt.Errorf("invalid %s: %q", field.name, form.Get(field.name))
		}
		*field.dest = value
	}
	return st, st.Validate()
}

// settingsManager is the single in-memory copy of the settings. It pushes
// changes to the sensor loop, timer, and history saver, and persists them.
type settingsManager struct {
	mu      sync.RWMutex
	value   Settings
	store   *store.Store
	sensor  *Sensor
	timer   *Timer
	camera  *camera.Camera
	changed chan struct{}
}

func newSettingsManager(value Settings, st *store.Store, sensor *Sensor, timer *Timer, cam *camera.Camera) *settingsManager {
	return &settingsManager{
		value: value, store: st, sensor: sensor, timer: timer, camera: cam,
		changed: make(chan struct{}, 1),
	}
}

func (m *settingsManager) Get() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.value
}

func (m *settingsManager) Changed() <-chan struct{} { return m.changed }

func (m *settingsManager) Apply(st Settings) error {
	if err := st.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := m.store.SaveSettings(raw); err != nil {
		return err
	}
	m.mu.Lock()
	m.value = st
	m.mu.Unlock()

	if m.timer != nil {
		if err := m.timer.SetWindow(st.Enabled, st.On, st.Off); err != nil {
			return err
		}
	}
	if m.sensor != nil {
		m.sensor.SetIntervals(st.intervals())
	}
	if m.camera != nil {
		m.camera.SetInterval(st.cameraInterval())
	}
	select {
	case m.changed <- struct{}{}:
	default:
	}
	return nil
}

// runHistorySaver uses a resettable ticker so a new history interval from
// /settings takes effect without a restart.
func runHistorySaver(ctx context.Context, settings *settingsManager, save func() error) {
	interval := settings.Get().historyInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-settings.Changed():
			interval = settings.Get().historyInterval()
			ticker.Reset(interval)
		case <-ticker.C:
			if err := save(); err != nil {
				log.Printf("history: %v", err)
			}
		}
	}
}
