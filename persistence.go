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
	return store.Reading{
		Time:         time.Now(),
		TemperatureF: snap.TemperatureF,
		HumidityPct:  snap.HumidityPct,
		Lux:          snap.Lux,
		WhiteCount:   snap.WhiteCount,
		Channels:     snap.Channels,
		Soil:         soil,
		LightOn:      plug.On,
		Status:       snap.Status,
	}
}

// loadSettings reads the JSON blob written by the config page and fills in
// fields missing from older databases.
func loadSettings(st *store.Store, defaults Settings) Settings {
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
	return settings
}
