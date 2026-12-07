package main

import (
	"embed"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"plantpi/internal/logging"
)

//go:embed templates/*.html
var templateFS embed.FS

type Server struct {
	sensor   SensorReader
	plug     Actuator
	timer    *Timer
	history  *store
	logs     *logging.Buffer
	settings *settingsManager
	demo     bool
	host     string
	tmpl     *template.Template
}

func NewServer(sensor SensorReader, plug Actuator, timer *Timer, history *store, logs *logging.Buffer, settings *settingsManager, demo bool) (*Server, error) {
	tmpl, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	return &Server{
		sensor: sensor, plug: plug, timer: timer, history: history, logs: logs,
		settings: settings, demo: demo, host: host, tmpl: tmpl,
	}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.index)
	mux.HandleFunc("GET /config", s.configPage)
	mux.HandleFunc("POST /config", s.saveConfig)
	mux.HandleFunc("POST /light", s.light)
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("GET /history", s.historyPage)
	mux.HandleFunc("GET /logs", s.logsPage)
	mux.HandleFunc("GET /logs.txt", s.logsText)
	mux.HandleFunc("GET /healthz", s.healthz)
	return logRequests(mux)
}

// statusWriter records the response code so access logs show redirects and
// errors, which is useful when debugging access from another device.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		log.Printf("http: %s %s -> %d (%s)", r.Method, r.URL.RequestURI(), recorder.status, r.RemoteAddr)
	})
}

type channelView struct {
	Name  string
	Value uint16
}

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
	Active      string
	Now         string
	Demo        bool
	Warnings    []string
	Sensor      SensorSnapshot
	Plug        PlugSnapshot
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

	view.Warnings = buildWarnings(sensorSnap, plugSnap)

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
	}
	view.Spectrum, view.SpectrumMax = buildSpectrum(sensorSnap)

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

// sensorStatus embeds the raw readings and adds the same spectrum bands the
// dashboard chart uses.
type sensorStatus struct {
	SensorSnapshot
	Spectrum []spectrumBand `json:"spectrum"`
}

type statusResponse struct {
	Time     time.Time     `json:"time"`
	Host     string        `json:"host"`
	Demo     bool          `json:"demo"`
	Status   string        `json:"status"`
	Warnings []string      `json:"warnings"`
	Sensor   sensorStatus  `json:"sensor"`
	Plug     PlugSnapshot  `json:"plug"`
	Schedule TimerSnapshot `json:"schedule"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	sensorSnap := s.sensor.Snapshot()
	plugSnap := s.plug.Snapshot()
	spectrum, _ := buildSpectrum(sensorSnap)
	response := statusResponse{
		Time:     time.Now(),
		Host:     s.host,
		Demo:     s.demo,
		Status:   worstStatus(sensorSnap.Status, plugSnap.Status),
		Warnings: buildWarnings(sensorSnap, plugSnap),
		Sensor: sensorStatus{
			SensorSnapshot: sensorSnap,
			Spectrum:       spectrum,
		},
		Plug:     plugSnap,
		Schedule: s.timer.Snapshot(),
	}
	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("encoding status: %v", err)
	}
}

type logsView struct {
	Active  string
	Now     string
	Lines   int
	Count   int
	Content string
}

// logsPage renders the in-memory log tail as a normal page with navigation.
// /logs.txt keeps the plain-text form used by scripts and agents.
func (s *Server) logsPage(w http.ResponseWriter, r *http.Request) {
	lines := logTailLines(r)
	rows := s.logs.Lines(lines)
	view := logsView{
		Active:  "logs",
		Now:     time.Now().Format("2006-01-02 15:04:05 MST"),
		Lines:   lines,
		Count:   len(rows),
		Content: strings.Join(rows, "\n"),
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "logs.html", view); err != nil {
		log.Printf("rendering logs: %v", err)
	}
}

// logsText serves the same tail as text/plain for curl and automation.
func (s *Server) logsText(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if rows := s.logs.Lines(logTailLines(r)); len(rows) > 0 {
		_, _ = w.Write([]byte(strings.Join(rows, "\n") + "\n"))
	}
}

func logTailLines(r *http.Request) int {
	lines := 200
	if n, err := strconv.Atoi(r.URL.Query().Get("lines")); err == nil && n > 0 {
		lines = min(n, 1000)
	}
	return lines
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}` + "\n"))
}
