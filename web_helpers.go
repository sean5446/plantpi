package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

func addWarning(warnings *[]string, name, status, detail string) {
	if status == "" || status == statusOK || status == statusConnecting {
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
func buildWarnings(sensorSnap SensorSnapshot, plugSnap PlugSnapshot, timerSnap TimerSnapshot) []string {
	var warnings []string
	// An override goes first. It is the one state where every other panel can
	// look healthy while the schedule is doing nothing at all, so it should
	// outrank a sensor that is merely noisy.
	if notice := overrideNotice(timerSnap, time.Now()); notice != "" {
		warnings = append(warnings, notice)
	}
	addWarning(&warnings, "Air sensor", sensorSnap.DHTStatus, sensorSnap.DHTError)
	addWarning(&warnings, "Light level", sensorSnap.VEMLStatus, sensorSnap.VEMLError)
	addWarning(&warnings, "Light spectrum", sensorSnap.ASStatus, sensorSnap.ASError)
	for _, soil := range sensorSnap.Soil {
		addWarning(&warnings, soil.Name, soil.Status, soil.Error)
		if soil.Pegged {
			warnings = append(warnings, fmt.Sprintf(
				"%s: reading %.2f V is outside its %.2f \u2192 %.2f V calibration, so the percentage is pinned at %.0f %% \u2014 recalibrate the probe",
				soil.Name, soil.Voltage, soil.DryV, soil.WetV, soil.Percent))
		}
	}
	addWarning(&warnings, "Grow light", plugSnap.Status, plugSnap.Error)
	return warnings
}

// overrideNotice describes a manual override in one sentence, or returns ""
// when the schedule is in charge. Worth saying loudly: an override outlives
// the session that set it and survives every restart of the browser, so the
// only evidence that a schedule is not running is this line.
func overrideNotice(snap TimerSnapshot, now time.Time) string {
	if snap.Manual == nil {
		return ""
	}
	notice := "Manual override: the grow light is held " +
		strings.ToUpper(onOff(*snap.Manual)) + " and the schedule is paused"
	if snap.ManualSince != nil {
		notice += ", set " + snap.ManualSince.Format("Mon 3:04 PM") +
			" (" + humanSince(now.Sub(*snap.ManualSince)) + " ago)"
	}
	if snap.Enabled {
		notice += ". Press Resume schedule to go back to " + snap.On + "-" + snap.Off
	}
	return notice
}

// humanSince is deliberately coarse. The reader needs to tell "a moment ago"
// from "all night", not to read a stopwatch.
func humanSince(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "moments"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		hours, minutes := int(d.Hours()), int(d.Minutes())%60
		if minutes == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh %dm", hours, minutes)
	default:
		return fmt.Sprintf("%d days", int(d.Hours())/24)
	}
}

// buildSpectrum turns raw channels into wavelength-ordered bands with their
// relative brightness for /status. The dashboard uses buildSpectrumBands.
func buildSpectrum(snap SensorSnapshot) (bands []spectrumBand) {
	var max uint16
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
	return bands
}

// connectionView is one sensor's link state, rendered as a bare colored dot.
// The dot carries no visible text: the device name and its state live in the
// tooltip and the accessible label, so a healthy dashboard is not a wall of
// the word "Connected". The JSON status strings ("ok", "warning",
// "disconnected") describe the sensor link, not the plant.
type connectionView struct {
	Class string
	Glyph string
	Label string // "VEML7700 — connected", used as tooltip and aria-label
}

// statePhrase is how one status reads to a person, in lower case so it can be
// appended to a device name.
func statePhrase(status string) (class, glyph, phrase string) {
	switch status {
	case statusOK:
		return "connected", "\u25cf", "connected"
	case statusConnecting:
		return "connecting", "\u25cc", "connecting\u2026"
	case statusWarning:
		return "warning", "\u25d0", "not responding, showing its last reading"
	default:
		return "disconnected", "\u25cb", "disconnected"
	}
}

// connectionBadge labels the dot with the device it belongs to, so hovering a
// reading says exactly which piece of hardware is behind it.
func connectionBadge(device, status string) connectionView {
	class, glyph, phrase := statePhrase(status)
	return connectionView{Class: class, Glyph: glyph, Label: device + " \u2014 " + phrase}
}

// connectionSummary is the whole-rack dot next to the Sensors heading.
func connectionSummary(status string) connectionView {
	class, glyph, _ := statePhrase(status)
	var label string
	switch status {
	case statusOK:
		label = "Every sensor is connected"
	case statusConnecting:
		label = "Waiting for the first reading from every sensor"
	case statusWarning:
		label = "At least one sensor is not responding"
	default:
		label = "No sensors are responding"
	}
	return connectionView{Class: class, Glyph: glyph, Label: label}
}

// overallStatus folds every device's status into the single one the header dot
// and /status report. An empty state belongs to hardware that is switched off,
// which is not a fault, so it is skipped. A device that has not answered yet is
// still settling rather than broken, and one broken device beside others that
// are still reporting is a warning, not a blackout.
func overallStatus(states ...string) string {
	var any, anyOK, anyConnecting, anyWarning, anyDown bool
	for _, state := range states {
		switch state {
		case "":
			continue
		case statusOK:
			anyOK = true
		case statusConnecting:
			anyConnecting = true
		case statusWarning:
			anyWarning = true
		default:
			anyDown = true
		}
		any = true
	}
	switch {
	case !any, !anyConnecting && !anyWarning && !anyDown:
		return statusOK
	case !anyWarning && !anyDown:
		return statusConnecting
	case anyOK || anyWarning:
		return statusWarning
	default:
		return statusDisconnected
	}
}
