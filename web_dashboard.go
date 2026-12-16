package main

import (
	"log"
	"net/http"
	"time"
)

// spectrumBand is one wavelength channel, used by both the rendered chart and
// the JSON status endpoint so remote debugging sees the same information.
type spectrumBand struct {
	Name       string  `json:"name"`
	Channel    int     `json:"channel"`
	Wavelength int     `json:"wavelength_nm"`
	Color      string  `json:"color"`
	Value      uint16  `json:"counts"`
	Percent    float64 `json:"relative_pct"`
	Visible    bool    `json:"visible"`
}

// spectrumColors maps the AS7343's named channels to their wavelength and
// an approximate color of that part of the spectrum.
var spectrumColors = map[string]struct {
	wavelength int
	color      string
}{
	"F1 405nm":  {405, "#7b2ff7"},
	"F2 425nm":  {425, "#5544ff"},
	"FZ 450nm":  {450, "#2f6bff"},
	"F3 475nm":  {475, "#00a6ff"},
	"F4 515nm":  {515, "#00d28a"},
	"F5 550nm":  {550, "#8bdb00"},
	"FY 555nm":  {555, "#c9db00"},
	"FXL 600nm": {600, "#ffb300"},
	"F6 640nm":  {640, "#ff6d00"},
	"F7 690nm":  {690, "#ff2f24"},
	"F8 745nm":  {745, "#b32418"},
	"NIR 855nm": {855, "#5d4037"},
}

type pageView struct {
	Active   string
	Now      string
	Demo     bool
	Warnings []string
	Sensor   SensorSnapshot
	Plug     PlugSnapshot
	Mode     string
	Desired  string
	// DesiredDiffers is true when the schedule wants a state the plug is not
	// in yet. Showing "desired" always just repeated the ON/OFF pill; showing
	// it only on a mismatch is the case worth reading.
	DesiredDiffers bool
	Next           string
	LastEvent      string
	// Override is the banner sentence, empty when the schedule is in charge.
	Override        string
	OverrideState   string
	Bands           []spectrumBandView
	RawBands        []spectrumBand
	SpectrumSummary spectrumSummary
	Error           string
	Message         string
}

func (s *Server) view(r *http.Request) pageView {
	sensorSnap := s.sensor.Snapshot()
	plugSnap := s.plug.Snapshot()
	timerSnap := s.timer.Snapshot()

	view := pageView{
		Active:    "dashboard",
		Now:       time.Now().Format("2006-01-02 15:04:05 MST"),
		Demo:      s.demo,
		Sensor:    sensorSnap,
		Plug:      plugSnap,
		LastEvent: timerSnap.LastEvent,
	}

	view.Warnings = appendCameraWarning(buildWarnings(sensorSnap, plugSnap, timerSnap), s.cameraSnapshot())

	// desiredOn is nil when nothing is driving the light, which is different
	// from wanting it off.
	var desiredOn *bool
	switch {
	case timerSnap.Manual != nil:
		view.Mode = "manual override"
		desiredOn = timerSnap.Manual
		view.Override = overrideNotice(timerSnap, time.Now())
		view.OverrideState = onOff(*timerSnap.Manual)
	case timerSnap.Enabled:
		view.Mode = "schedule"
		desiredOn = timerSnap.Desired
	default:
		view.Mode = "idle (use the manual buttons)"
	}
	if desiredOn != nil {
		view.Desired = onOff(*desiredOn)
		view.DesiredDiffers = plugSnap.OK && *desiredOn != plugSnap.On
	} else {
		view.Desired = "—"
	}

	if timerSnap.Next != nil {
		view.Next = timerSnap.Next.Format("Mon 15:04") + " → " + onOff(timerSnap.NextOn)
	}

	view.SpectrumSummary = buildSpectrumBands(sensorSnap.Channels)
	view.Bands = view.SpectrumSummary.Bands
	view.RawBands = buildSpectrum(sensorSnap)

	query := r.URL.Query()
	view.Message = query.Get("saved")
	if view.Message == "1" {
		view.Message = "Schedule saved."
	}
	view.Error = query.Get("err")
	return view
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "index.html", s.view(r)); err != nil {
		log.Printf("rendering index: %v", err)
	}
}

func (s *Server) light(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/?err=invalid+form", http.StatusSeeOther)
		return
	}
	switch r.Form.Get("action") {
	case "on":
		value := true
		s.timer.SetManual(&value)
	case "off":
		value := false
		s.timer.SetManual(&value)
	case "resume":
		s.timer.SetManual(nil)
	default:
		http.Redirect(w, r, "/?err=unknown+action", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
