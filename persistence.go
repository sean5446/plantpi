package main

import (
	"encoding/json"
	"time"

	"plantpi/internal/store"
)

// persistReading converts the live snapshots into the store's own record type.
// Keeping the conversion here lets the persistence package stay independent of
// the dashboard and sensor types.
func persistReading(snap SensorSnapshot, plug PlugSnapshot) store.Reading {
	soil := make([]store.Soil, len(snap.Soil))
	for i, probe := range snap.Soil {
		soil[i] = store.Soil{
			Name:     probe.Name,
			Channel:  probe.Channel,
			Raw:      probe.Raw,
			Voltage:  probe.Voltage,
			Percent:  probe.Percent,
			OK:       probe.OK,
			Error:    probe.Error,
			Status:   probe.Status,
			LastGood: probe.LastGood,
			DryV:     probe.DryV,
			WetV:     probe.WetV,
		}
	}
	reading := store.Reading{
		Time:     time.Now(),
		Channels: snap.Channels,
		Soil:     soil,
		LightOn:  plug.On,
		Status:   snap.Status,
	}
	// Only record a measurement once its sensor has actually produced one. The
	// snapshot starts zeroed and keeps the last good value afterwards, so
	// before the first successful read these fields are 0 -- and 0 degrees, or
	// 0 lux, reads as data rather than as the absence of it. A failed read
	// after a good one still stores the last known value, which is the point
	// of keeping it; it is the never-read case that has nothing to say.
	if snap.dhtLastGood != nil {
		temperature, humidity := snap.TemperatureF, snap.HumidityPct
		reading.TemperatureF, reading.HumidityPct = &temperature, &humidity
	}
	if snap.vemlLastGood != nil {
		lux, white := snap.Lux, snap.WhiteCount
		reading.Lux, reading.WhiteCount = &lux, &white
	}
	return reading
}

// loadSettings reads the JSON blob written by the config page and fills in
// fields missing from older databases.
func loadSettings(st *store.Store, defaults Settings, floor int) Settings {
	raw, ok, err := st.LoadSettings()
	if err != nil || !ok {
		return defaults
	}
	var settings Settings
	if json.Unmarshal(raw, &settings) != nil {
		return defaults
	}
	if settings.On == "" {
		settings.On = defaults.On
	}
	if settings.Off == "" {
		settings.Off = defaults.Off
	}
	for _, field := range []struct {
		value    *int
		fallback int
	}{
		{&settings.DHT, defaults.DHT}, {&settings.Light, defaults.Light},
		{&settings.Spectrum, defaults.Spectrum}, {&settings.Soil, defaults.Soil},
		{&settings.History, defaults.History}, {&settings.Camera, defaults.Camera},
	} {
		if *field.value == 0 {
			*field.value = field.fallback
		}
	}
	// Stored intervals are clamped, not rejected. They were written by some
	// earlier version of this program -- by a demo instance sampling every
	// two seconds, or by a build from before the floor existed -- and a
	// value the page would no longer accept must not be the reason the
	// service refuses to boot on the next upgrade.
	settings.clampIntervals(floor)
	return settings
}
