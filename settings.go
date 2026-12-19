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

// Minimum and maximum polling period, as the settings page enforces them.
// Stored values stay in seconds -- every consumer wants a duration -- but the
// page is in minutes: nobody can read 14400 seconds as "four hours".
const (
	minIntervalSeconds = 60
	maxIntervalSeconds = 24 * 60 * 60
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
	// Demo mode deliberately samples far faster than the page allows, to keep
	// the preview moving. Everywhere else a flag below the floor is clamped to
	// it, so the running cadence matches what the settings page reports --
	// otherwise -dht-interval 10s would sample six times a minute while the
	// page insisted it was once.
	floor := minIntervalSeconds
	if cfg.Demo {
		floor = 2
	}
	seconds := func(d time.Duration) int {
		v := int(d / time.Second)
		if v < floor {
			v = floor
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

// Validate takes the shortest acceptable interval rather than assuming the
// page's one-minute floor. The floor is a limit on what a person can type:
// demo mode samples far faster, from flags, and should not be refused for it.
func (st Settings) Validate(minSeconds int) error {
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
		if seconds < minSeconds || seconds > maxIntervalSeconds {
			// Said in the page's own units, since that is where it is typed.
			return fmt.Errorf("%s interval must be %d..%d minutes",
				name, minIntervalSeconds/60, maxIntervalSeconds/60)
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
	// The form is in minutes; everything downstream wants seconds.
	for _, field := range []struct {
		name string
		dest *int
	}{
		{"dht_m", &st.DHT}, {"light_m", &st.Light}, {"spectrum_m", &st.Spectrum},
		{"soil_m", &st.Soil}, {"history_m", &st.History},
		{"camera_m", &st.Camera},
	} {
		value, err := strconv.Atoi(form.Get(field.name))
		if err != nil {
			return Settings{}, fmt.Errorf("invalid %s: %q", field.name, form.Get(field.name))
		}
		*field.dest = value * 60
	}
	return st, st.Validate(minIntervalSeconds)
}

// settingsManager is the single in-memory copy of the settings. It pushes
// changes to the sensor loop, timer, and history saver, and persists them.
type settingsManager struct {
	mu sync.RWMutex
	// minInterval is the shortest interval this instance accepts. Demo mode
	// runs faster than the page's floor on purpose.
	minInterval int
	value       Settings
	store       *store.Store
	sensor      *Sensor
	timer       *Timer
	camera      *camera.Camera
	changed     chan struct{}
}

func newSettingsManager(value Settings, st *store.Store, sensor *Sensor, timer *Timer, cam *camera.Camera) *settingsManager {
	return newSettingsManagerWithFloor(minIntervalSeconds, value, st, sensor, timer, cam)
}

func newSettingsManagerWithFloor(minInterval int, value Settings, st *store.Store, sensor *Sensor, timer *Timer, cam *camera.Camera) *settingsManager {
	return &settingsManager{
		minInterval: minInterval,
		value:       value, store: st, sensor: sensor, timer: timer, camera: cam,
		changed: make(chan struct{}, 1),
	}
}

func (m *settingsManager) Get() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.value
}

func (m *settingsManager) Changed() <-chan struct{} { return m.changed }

// clampIntervals pulls every sampling interval inside the allowed range.
func (s *Settings) clampIntervals(floor int) {
	for _, value := range []*int{&s.DHT, &s.Light, &s.Spectrum, &s.Soil, &s.History, &s.Camera} {
		if *value < floor {
			*value = floor
		}
		if *value > maxIntervalSeconds {
			*value = maxIntervalSeconds
		}
	}
}

func (m *settingsManager) Apply(st Settings) error {
	if err := st.Validate(m.minInterval); err != nil {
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

// intervalMinutes renders a stored interval for the settings form. It rounds up
// and never returns zero, so a sub-minute interval -- which only demo mode sets
// -- still shows the smallest value the form will accept rather than a 0 the
// form would reject.
func intervalMinutes(seconds int) int {
	minutes := (seconds + 59) / 60
	if minutes < 1 {
		minutes = 1
	}
	return minutes
}

// humanInterval spells out the long intervals, where the number of minutes
// stops being something you can picture. Short ones get nothing: "5" minutes
// needs no gloss, and a hint on every field is just noise.
func humanInterval(seconds int) string {
	minutes := intervalMinutes(seconds)
	if minutes < 60 {
		return ""
	}
	hours, rest := minutes/60, minutes%60
	unit := "hours"
	if hours == 1 {
		unit = "hour"
	}
	if rest == 0 {
		return fmt.Sprintf("%d %s", hours, unit)
	}
	return fmt.Sprintf("%d %s %d min", hours, unit, rest)
}
