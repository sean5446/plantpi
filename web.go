package main

import (
	"embed"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"
)

//go:embed templates/index.html
var templateFS embed.FS

type Server struct {
	sensor SensorReader
	plug   PlugControl
	timer  *Timer
	demo   bool
	tmpl   *template.Template
}

func NewServer(sensor SensorReader, plug PlugControl, timer *Timer, demo bool) (*Server, error) {
	tmpl, err := template.ParseFS(templateFS, "templates/index.html")
	if err != nil {
		return nil, err
	}
	return &Server{sensor: sensor, plug: plug, timer: timer, demo: demo, tmpl: tmpl}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.index)
	mux.HandleFunc("POST /timer", s.saveTimer)
	mux.HandleFunc("POST /light", s.light)
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("GET /healthz", s.healthz)
	return mux
}

type channelView struct {
	Name  string
	Value uint16
}

// spectrumBand is one wavelength channel, ready for the server-rendered chart.
type spectrumBand struct {
	Name       string
	Wavelength int
	Color      string
	Value      uint16
	Percent    float64
	Visible    bool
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
	Now         string
	Demo        bool
	Warnings    []string
	Sensor      SensorSnapshot
	Plug        PlugSnapshot
	Enabled     bool
	OnTime      string
	OffTime     string
	Mode        string
	Desired     string
	Next        string
	LastEvent   string
	Spectrum    []spectrumBand
	SpectrumMax uint16
	Channels    []channelView
	Error       string
	Message     string
}

func addWarning(view *pageView, name, status, detail string) {
	if status == "" || status == statusOK {
		return
	}
	message := name + ": " + status
	if detail != "" {
		message += " — " + detail
	}
	view.Warnings = append(view.Warnings, message)
}

func (s *Server) view(r *http.Request) pageView {
	sensorSnap := s.sensor.Snapshot()
	plugSnap := s.plug.Snapshot()
	timerSnap := s.timer.Snapshot()

	view := pageView{
		Now:       time.Now().Format("2006-01-02 15:04:05 MST"),
		Demo:      s.demo,
		Sensor:    sensorSnap,
		Plug:      plugSnap,
		Enabled:   timerSnap.Enabled,
		OnTime:    timerSnap.On,
		OffTime:   timerSnap.Off,
		LastEvent: timerSnap.LastEvent,
	}

	addWarning(&view, "Air sensor", sensorSnap.DHTStatus, sensorSnap.DHTError)
	addWarning(&view, "Light level", sensorSnap.VEMLStatus, sensorSnap.VEMLError)
	addWarning(&view, "Light spectrum", sensorSnap.ASStatus, sensorSnap.ASError)
	for _, soil := range sensorSnap.Soil {
		addWarning(&view, soil.Name, soil.Status, soil.Error)
	}
	addWarning(&view, "Grow light", plugSnap.Status, plugSnap.Error)

	switch {
	case timerSnap.Manual != nil:
		view.Mode = "manual override"
		view.Desired = onOff(*timerSnap.Manual)
	case timerSnap.Enabled:
		view.Mode = "schedule"
		if timerSnap.Desired != nil {
			view.Desired = onOff(*timerSnap.Desired)
		}
	default:
		view.Mode = "idle (use the manual buttons)"
		view.Desired = "—"
	}

	if timerSnap.Next != nil {
		view.Next = timerSnap.Next.Format("Mon 15:04") + " → " + onOff(timerSnap.NextOn)
	}

	for i, value := range sensorSnap.Channels {
		name := "CH" + strconv.Itoa(i)
		if i < len(as7343ChannelNames) {
			name = as7343ChannelNames[i]
		}
		view.Channels = append(view.Channels, channelView{Name: name, Value: value})

		meta, ok := spectrumColors[name]
		if !ok {
			continue // aggregate channels have no single wavelength
		}
		if value > view.SpectrumMax {
			view.SpectrumMax = value
		}
		view.Spectrum = append(view.Spectrum, spectrumBand{
			Name:       name,
			Wavelength: meta.wavelength,
			Color:      meta.color,
			Value:      value,
			Visible:    meta.wavelength <= 700,
		})
	}
	sort.Slice(view.Spectrum, func(i, j int) bool {
		return view.Spectrum[i].Wavelength < view.Spectrum[j].Wavelength
	})
	for i := range view.Spectrum {
		if view.SpectrumMax > 0 {
			view.Spectrum[i].Percent = float64(view.Spectrum[i].Value) / float64(view.SpectrumMax) * 100
		}
		if view.Spectrum[i].Value > 0 && view.Spectrum[i].Percent < 2 {
			view.Spectrum[i].Percent = 2 // keep tiny readings visible
		}
	}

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
	if err := s.tmpl.Execute(w, s.view(r)); err != nil {
		log.Printf("rendering index: %v", err)
	}
}

func (s *Server) saveTimer(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/?err=invalid+form", http.StatusSeeOther)
		return
	}
	enabled := r.Form.Get("enabled") == "on"
	if err := s.timer.SetWindow(enabled, r.Form.Get("on"), r.Form.Get("off")); err != nil {
		http.Redirect(w, r, "/?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/?saved=1", http.StatusSeeOther)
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

type statusResponse struct {
	Time     time.Time      `json:"time"`
	Sensor   SensorSnapshot `json:"sensor"`
	Plug     PlugSnapshot   `json:"plug"`
	Schedule TimerSnapshot  `json:"schedule"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	response := statusResponse{
		Time:     time.Now(),
		Sensor:   s.sensor.Snapshot(),
		Plug:     s.plug.Snapshot(),
		Schedule: s.timer.Snapshot(),
	}
	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("encoding status: %v", err)
	}
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}` + "\n"))
}
