package main

import (
	"sort"
	"strconv"
)

func addWarning(warnings *[]string, name, status, detail string) {
	if status == "" || status == statusOK {
		return
	}
	message := name + ": " + status
	if detail != "" {
		message += " — " + detail
	}
	*warnings = append(*warnings, message)
}

// buildWarnings is shared by the HTML page and /status, so a remote machine
// sees exactly the same "needs attention" list as the dashboard.
func buildWarnings(sensorSnap SensorSnapshot, plugSnap PlugSnapshot) []string {
	var warnings []string
	addWarning(&warnings, "Air sensor", sensorSnap.DHTStatus, sensorSnap.DHTError)
	addWarning(&warnings, "Light level", sensorSnap.VEMLStatus, sensorSnap.VEMLError)
	addWarning(&warnings, "Light spectrum", sensorSnap.ASStatus, sensorSnap.ASError)
	for _, soil := range sensorSnap.Soil {
		addWarning(&warnings, soil.Name, soil.Status, soil.Error)
	}
	addWarning(&warnings, "Grow light", plugSnap.Status, plugSnap.Error)
	return warnings
}

// buildSpectrum turns raw channels into wavelength-ordered bands with their
// relative brightness, for both the chart and /status.
func buildSpectrum(snap SensorSnapshot) (bands []spectrumBand, max uint16) {
	for i, value := range snap.Channels {
		name := "CH" + strconv.Itoa(i)
		if i < len(as7343ChannelNames) {
			name = as7343ChannelNames[i]
		}
		meta, ok := spectrumColors[name]
		if !ok {
			continue // aggregate channels have no single wavelength
		}
		if value > max {
			max = value
		}
		bands = append(bands, spectrumBand{
			Name:       name,
			Channel:    i,
			Wavelength: meta.wavelength,
			Color:      meta.color,
			Value:      value,
			Visible:    meta.wavelength <= 700,
		})
	}
	sort.Slice(bands, func(i, j int) bool {
		return bands[i].Wavelength < bands[j].Wavelength
	})
	for i := range bands {
		if max > 0 {
			bands[i].Percent = float64(bands[i].Value) / float64(max) * 100
		}
		if bands[i].Value > 0 && bands[i].Percent < 2 {
			bands[i].Percent = 2 // keep tiny readings visible
		}
	}
	return bands, max
}

func worstStatus(states ...string) string {
	status := statusOK
	for _, state := range states {
		if state == statusDisconnected {
			return statusDisconnected
		}
		if state == statusWarning {
			status = statusWarning
		}
	}
	return status
}
