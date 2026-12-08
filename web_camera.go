package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"plantpi/internal/camera"
)

// SetCamera attaches the camera after construction. It is a setter rather than
// a NewServer argument so the camera stays an optional extra: a build without
// one, and the older tests, keep working unchanged.
func (s *Server) SetCamera(cam *camera.Camera) { s.camera = cam }

// cameraRoutes registers everything under /camera.
func (s *Server) cameraRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /camera", s.cameraPage)
	mux.HandleFunc("GET /camera/live.jpg", s.cameraLive)
	mux.HandleFunc("GET /camera/frames.json", s.cameraFrames)
	mux.HandleFunc("GET /camera/frames/{name}", s.cameraFrame)
	mux.HandleFunc("POST /camera/capture", s.cameraCapture)
}

type cameraView struct {
	Active     string
	Now        string
	Demo       bool
	Snapshot   camera.Snapshot
	Connection connectionView
	Warnings   []string
	IntervalS  int
	LiveEveryS int
	Size       string
	Span       string
	Error      string
	Message    string
}

// appendCameraWarning adds the camera to the "needs attention" list the
// dashboard and /status share. A disabled camera has an empty status and is
// skipped, so turning the feature off is not reported as a fault.
func appendCameraWarning(warnings []string, snap camera.Snapshot) []string {
	addWarning(&warnings, "Camera", snap.Status, snap.Error)
	return warnings
}

// cameraSnapshot is nil-safe, so pages and /status work in a build where no
// camera was attached.
func (s *Server) cameraSnapshot() camera.Snapshot {
	if s.camera == nil {
		return camera.Snapshot{Device: "none"}
	}
	return s.camera.Snapshot()
}

// cameraDeviceLabel names the camera in its status tooltip the way the sensor
// dots name theirs. The device string is whatever the capture program reported,
// which is empty until the first capture succeeds.
func cameraDeviceLabel(snap camera.Snapshot) string {
	if snap.Device == "" || snap.Device == "none" {
		return "Camera"
	}
	return snap.Device
}

func (s *Server) cameraPage(w http.ResponseWriter, r *http.Request) {
	snap := s.cameraSnapshot()
	query := r.URL.Query()
	view := cameraView{
		Active:     "camera",
		Now:        time.Now().Format("2006-01-02 15:04:05 MST"),
		Demo:       s.demo,
		Snapshot:   snap,
		Connection: connectionBadge(cameraDeviceLabel(snap), snap.Status),
		Warnings:   appendCameraWarning(nil, snap),
		IntervalS:  s.settings.Get().Camera,
		LiveEveryS: 5,
		Size:       humanBytes(snap.Bytes),
		Error:      query.Get("err"),
	}
	if query.Get("captured") == "1" {
		view.Message = "Frame captured."
	}
	if snap.Oldest != nil && snap.Latest != nil {
		view.Span = snap.Oldest.Taken.Format("2006-01-02 15:04") +
			" → " + snap.Latest.Taken.Format("2006-01-02 15:04")
	}
	if s.camera != nil {
		// Asking for a live still faster than the throttle allows only queues
		// requests behind it, so the page polls at exactly the throttle rate.
		if seconds := int(s.camera.LiveEvery().Seconds()); seconds > 0 {
			view.LiveEveryS = seconds
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "camera.html", view); err != nil {
		log.Printf("rendering camera: %v", err)
	}
}

// cameraLive serves the current live still. It is deliberately a JPEG endpoint
// the page reloads on a timer rather than an MJPEG stream: on a Pi Zero 2 W a
// continuous stream keeps the camera pipeline and a core busy for as long as a
// browser tab is open, which is the same CPU the sampling loop needs.
func (s *Server) cameraLive(w http.ResponseWriter, r *http.Request) {
	if s.camera == nil {
		http.Error(w, "no camera", http.StatusServiceUnavailable)
		return
	}
	body, takenAt, err := s.camera.Live(r.Context())
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, camera.ErrDisabled) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Last-Modified", takenAt.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

func (s *Server) cameraFrames(w http.ResponseWriter, r *http.Request) {
	frames, err := s.cameraFrameList()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Newest frames matter most to the player, but the timelapse plays forward,
	// so the list stays oldest-first and the caller can take the tail.
	if limit, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && limit > 0 && limit < len(frames) {
		frames = frames[len(frames)-limit:]
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"count":  len(frames),
		"frames": frames,
	}); err != nil {
		log.Printf("encoding frames: %v", err)
	}
}

func (s *Server) cameraFrameList() ([]camera.Frame, error) {
	if s.camera == nil {
		return []camera.Frame{}, nil
	}
	frames, err := s.camera.Frames()
	if err != nil {
		return nil, err
	}
	if frames == nil {
		frames = []camera.Frame{}
	}
	return frames, nil
}

func (s *Server) cameraFrame(w http.ResponseWriter, r *http.Request) {
	if s.camera == nil {
		http.Error(w, "no camera", http.StatusServiceUnavailable)
		return
	}
	name := r.PathValue("name")
	file, err := s.camera.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// Stored frames never change, so they can be cached hard.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func (s *Server) cameraCapture(w http.ResponseWriter, r *http.Request) {
	if s.camera == nil {
		http.Redirect(w, r, "/camera?err="+url.QueryEscape("no camera"), http.StatusSeeOther)
		return
	}
	if _, err := s.camera.CaptureFrame(r.Context()); err != nil {
		http.Redirect(w, r, "/camera?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/camera?captured=1", http.StatusSeeOther)
}

// humanBytes keeps the archive size readable on the page.
func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f kB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
