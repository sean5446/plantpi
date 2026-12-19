package main

import (
	"context"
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
	mux.HandleFunc("POST /camera/timelapse", s.cameraRenderTimelapse)
	mux.HandleFunc("GET /camera/timelapse.mp4", s.cameraTimelapse)
	mux.HandleFunc("GET /camera/timelapse.gif", s.cameraTimelapseGIF)
	mux.HandleFunc("GET /camera/timelapse.json", s.cameraTimelapseState)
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
	Video      videoView
	GIF        videoView
	VideoFPS   int
	GIFMax     int
}

// videoView is the timelapse film's state as the page needs it.
type videoView struct {
	Available bool // there is a camera archive at all
	Ready     bool // a rendered file is on disk
	Rendering bool
	Stale     bool // frames have arrived since it was built
	Frames    int
	Size      string
	Built     string
	Error     string
	Runtime   string // how long the film runs
	Sampled   bool   // the archive was thinned to fit the format's cap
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
	if query.Get("rendering") == "1" {
		view.Message = "Building the timelapse. This page will refresh when it is done."
	}
	view.Video = s.timelapseView(snap, s.timelapseRenderer(camera.MP4))
	view.GIF = s.timelapseView(snap, s.timelapseRenderer(camera.GIF))
	view.VideoFPS = camera.VideoFPS
	view.GIFMax = camera.GIF.MaxFrames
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

// timelapseRenderer picks the renderer for a format, or nil when there is no
// archive to render.
func (s *Server) timelapseRenderer(format camera.Format) *camera.Video {
	if s.camera == nil {
		return nil
	}
	if format.File == camera.GIF.File {
		return s.camera.GIF()
	}
	return s.camera.Video()
}

// timelapseView gathers what the page shows about one rendered film.
func (s *Server) timelapseView(snap camera.Snapshot, video *camera.Video) videoView {
	if video == nil {
		return videoView{}
	}
	state := video.State()
	view := videoView{
		Available: true,
		Ready:     video.Ready(),
		Rendering: state.Rendering,
		Frames:    state.Frames,
		Error:     state.Error,
	}
	if view.Ready {
		view.Stale = video.Stale()
	}
	if state.Built != nil {
		view.Built = state.Built.Format("2006-01-02 15:04")
	}
	if size := video.Size(); size > 0 {
		view.Size = humanBytes(size)
	}
	if state.Frames > 0 {
		view.Runtime = humanRuntime(state.Frames)
		view.Sampled = video.Format().MaxFrames > 0 && snap.Frames > video.Format().MaxFrames
	}
	// A film built before this process started leaves no state behind, so
	// the page would offer no hint of what is already on disk. The archive's
	// own frame count is the honest stand-in until the next render.
	if view.Ready && state.Built == nil {
		view.Frames = snap.Frames
		view.Runtime = humanRuntime(snap.Frames)
		view.Stale = true
	}
	return view
}

// humanRuntime says how long the film runs, which is the thing people
// actually want to know before clicking play.
func humanRuntime(frames int) string {
	seconds := float64(frames) / float64(camera.VideoFPS)
	switch {
	case seconds < 1:
		return "under a second"
	case seconds < 60:
		return fmt.Sprintf("%.0f seconds", seconds)
	default:
		return fmt.Sprintf("%d min %02d s", int(seconds)/60, int(seconds)%60)
	}
}

func (s *Server) cameraRenderTimelapse(w http.ResponseWriter, r *http.Request) {
	fail := func(msg string) {
		http.Redirect(w, r, "/camera?err="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	format := camera.MP4
	if r.FormValue("format") == "gif" {
		format = camera.GIF
	}
	video := s.timelapseRenderer(format)
	if video == nil {
		fail("no camera archive to assemble")
		return
	}
	if video.State().Rendering {
		http.Redirect(w, r, "/camera?rendering=1", http.StatusSeeOther)
		return
	}
	if frames, err := s.camera.Frames(); err != nil || len(frames) == 0 {
		fail("no frames to assemble yet")
		return
	}
	// Detached from the request: a render outlives the redirect that started
	// it, and on a Pi a season of stills takes minutes rather than seconds.
	// The ceiling is there so a wedged ffmpeg cannot hold the lock forever.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := video.Render(ctx); err != nil {
			log.Printf("camera: timelapse render: %v", err)
		}
	}()
	http.Redirect(w, r, "/camera?rendering=1", http.StatusSeeOther)
}

func (s *Server) cameraTimelapse(w http.ResponseWriter, r *http.Request) {
	s.serveTimelapse(w, r, camera.MP4)
}

func (s *Server) cameraTimelapseGIF(w http.ResponseWriter, r *http.Request) {
	s.serveTimelapse(w, r, camera.GIF)
}

func (s *Server) serveTimelapse(w http.ResponseWriter, r *http.Request, format camera.Format) {
	video := s.timelapseRenderer(format)
	if video == nil || !video.Ready() {
		http.Error(w, "no timelapse has been built yet", http.StatusNotFound)
		return
	}
	// ServeFile gives range requests, so a browser can scrub the video
	// instead of downloading all of it before playing.
	http.ServeFile(w, r, video.Path())
}

// formatState is one film's state: what the renderer remembers, plus what
// the file on disk says regardless of which process built it.
type formatState struct {
	camera.VideoState
	Ready bool  `json:"ready"`
	Bytes int64 `json:"bytes"`
	Stale bool  `json:"stale"`
}

func (s *Server) cameraTimelapseState(w http.ResponseWriter, r *http.Request) {
	// The page polls this to answer "is anything still going", but the
	// per-format state is reported too: an earlier version returned only
	// the running render, so a failed one left an empty object and the
	// reason for the failure was only in the log.
	body := struct {
		Rendering bool                   `json:"rendering"`
		Formats   map[string]formatState `json:"formats"`
	}{Formats: map[string]formatState{}}

	for _, format := range []camera.Format{camera.MP4, camera.GIF} {
		video := s.timelapseRenderer(format)
		if video == nil {
			continue
		}
		state := video.State()
		// Ready and Bytes come from the file, not from the render state,
		// which lives only in memory: after a restart the state is empty
		// while the film is still on disk and still being served, and an
		// endpoint answering "nothing here" about a file it will hand you
		// is simply wrong.
		body.Formats[format.Name] = formatState{
			VideoState: state,
			Ready:      video.Ready(),
			Bytes:      video.Size(),
			Stale:      video.Stale(),
		}
		body.Rendering = body.Rendering || state.Rendering
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("camera: writing timelapse state: %v", err)
	}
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
