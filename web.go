package main

import (
	"embed"
	"html/template"
	"log"
	"net/http"
	"os"

	"plantpi/internal/camera"
	"plantpi/internal/logging"
	"plantpi/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

type Server struct {
	sensor   SensorReader
	plug     Actuator
	timer    *Timer
	history  *store.Store
	logs     *logging.Buffer
	settings *settingsManager
	camera   *camera.Camera
	demo     bool
	host     string
	tmpl     *template.Template
}

func NewServer(sensor SensorReader, plug Actuator, timer *Timer, history *store.Store, logs *logging.Buffer, settings *settingsManager, demo bool) (*Server, error) {
	tmpl, err := template.New("").Funcs(template.FuncMap{
		"conn":        connectionBadge,
		"connSummary": connectionSummary,
	}).ParseFS(templateFS, "templates/*.html")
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
	s.cameraRoutes(mux)
	staticHandler := http.FileServer(http.FS(staticFS))
	mux.Handle("GET /static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		staticHandler.ServeHTTP(w, r)
	}))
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
