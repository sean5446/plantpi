package main

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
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

// staticVersion fingerprints the embedded browser assets. They are served with
// a long max-age, so without a changing URL an upgraded Pi would keep handing
// browsers the previous day's cached JavaScript.
var staticVersion = fingerprintStatic()

func fingerprintStatic() string {
	sum := sha256.New()
	entries, err := fs.ReadDir(staticFS, "static")
	if err != nil {
		return "dev"
	}
	for _, entry := range entries {
		body, err := staticFS.ReadFile("static/" + entry.Name())
		if err != nil {
			continue
		}
		sum.Write([]byte(entry.Name()))
		sum.Write(body)
	}
	return hex.EncodeToString(sum.Sum(nil))[:10]
}

// assetURL is the cache-busting URL for one embedded static file.
func assetURL(name string) string {
	return "/static/" + name + "?v=" + staticVersion
}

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
		"asset":       assetURL,
		"minutes":     intervalMinutes,
		"human":       humanInterval,
		"field":       newIntervalField,
		"vpdGauge":    newVPDGauge,
		"airReading":  airReading,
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
	mux.HandleFunc("GET /settings", s.settingsPage)
	mux.HandleFunc("POST /settings", s.saveSettings)
	mux.HandleFunc("GET /config", redirectToSettings)
	mux.HandleFunc("POST /config", redirectToSettings)
	mux.HandleFunc("POST /light", s.light)
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("GET /history", s.historyPage)
	s.eventRoutes(mux)
	mux.HandleFunc("GET /logs", redirectToSettings)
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
