package main

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plantpi/internal/camera"
)

// newCameraTestServer is the demo server with a fake camera writing into a
// temporary directory, so the handlers are exercised end to end without
// touching hardware.
func newCameraTestServer(t *testing.T) (*Server, *camera.Camera) {
	t.Helper()
	server := newTestServer(t)
	archive, err := camera.NewArchive(filepath.Join(t.TempDir(), "frames"), 10, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	fake := camera.NewFake()
	fake.Width, fake.Height = 64, 48
	cam := camera.New(fake, archive, true, time.Millisecond, time.Minute)
	server.SetCamera(cam)
	return server, cam
}

func get(t *testing.T, server *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestCameraPageRenders(t *testing.T) {
	server, _ := newCameraTestServer(t)
	recorder := get(t, server, "/camera")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /camera returned %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{"/camera/live.jpg", "/camera/capture", "/static/camera.js", "Timelapse"} {
		if !strings.Contains(body, want) {
			t.Errorf("camera page is missing %q", want)
		}
	}
}

func TestCameraTabIsInTheNav(t *testing.T) {
	server, _ := newCameraTestServer(t)
	for _, path := range []string{"/", "/camera", "/config", "/logs"} {
		body := get(t, server, path).Body.String()
		if !strings.Contains(body, `href="/camera"`) {
			t.Errorf("%s has no Camera tab", path)
		}
	}
	// The Camera tab marks itself current only on its own page.
	if !strings.Contains(get(t, server, "/camera").Body.String(), `href="/camera" class="active"`) {
		t.Error("the Camera tab is not highlighted on /camera")
	}
}

func TestLiveStillIsServedAsJPEG(t *testing.T) {
	server, _ := newCameraTestServer(t)
	recorder := get(t, server, "/camera/live.jpg")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /camera/live.jpg returned %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Errorf("content type = %q, want image/jpeg", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("live stills must not be cached, got %q", got)
	}
	if _, err := jpeg.Decode(bytes.NewReader(recorder.Body.Bytes())); err != nil {
		t.Errorf("live still is not a valid JPEG: %v", err)
	}
}

func TestCaptureStoresAFrameAndServesItBack(t *testing.T) {
	server, _ := newCameraTestServer(t)

	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/camera/capture", nil))
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("POST /camera/capture returned %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Location"); got != "/camera?captured=1" {
		t.Errorf("redirect = %q", got)
	}

	listing := get(t, server, "/camera/frames.json")
	if listing.Code != http.StatusOK {
		t.Fatalf("GET /camera/frames.json returned %d", listing.Code)
	}
	var frames struct {
		Count  int            `json:"count"`
		Frames []camera.Frame `json:"frames"`
	}
	if err := json.Unmarshal(listing.Body.Bytes(), &frames); err != nil {
		t.Fatal(err)
	}
	if frames.Count != 1 || len(frames.Frames) != 1 {
		t.Fatalf("frames.json = %+v, want one frame", frames)
	}

	frame := get(t, server, "/camera/frames/"+frames.Frames[0].Name)
	if frame.Code != http.StatusOK {
		t.Fatalf("GET stored frame returned %d", frame.Code)
	}
	if _, err := jpeg.Decode(bytes.NewReader(frame.Body.Bytes())); err != nil {
		t.Errorf("stored frame is not a valid JPEG: %v", err)
	}
}

// A frame name from the URL must never escape the archive directory.
func TestFrameHandlerRejectsOddNames(t *testing.T) {
	server, _ := newCameraTestServer(t)
	for _, name := range []string{"..%2f..%2fplantpi.db", "plantpi.db", "frame-nope.jpg"} {
		if code := get(t, server, "/camera/frames/"+name).Code; code != http.StatusNotFound {
			t.Errorf("GET /camera/frames/%s returned %d, want 404", name, code)
		}
	}
}

func TestStatusIncludesCamera(t *testing.T) {
	server, cam := newCameraTestServer(t)
	if _, err := cam.CaptureFrame(t.Context()); err != nil {
		t.Fatal(err)
	}

	var response statusResponse
	if err := json.Unmarshal(get(t, server, "/status").Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.Camera.Enabled || response.Camera.Status != camera.StatusOK {
		t.Errorf("camera status = %+v", response.Camera)
	}
	if response.Camera.Frames != 1 || response.Camera.Latest == nil {
		t.Errorf("camera frame counts = %+v", response.Camera)
	}
	if response.Camera.Device == "" {
		t.Error("camera device name is empty")
	}
}

// A camera that has never produced a frame must show up in the shared "needs
// attention" list, just like a disconnected soil probe.
func TestDisconnectedCameraWarnsEverywhere(t *testing.T) {
	server := newTestServer(t)
	archive, err := camera.NewArchive(filepath.Join(t.TempDir(), "frames"), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	cam := camera.New(nil, archive, true, time.Second, time.Minute)
	cam.SetDeviceError("No cameras available!")
	server.SetCamera(cam)

	var response statusResponse
	if err := json.Unmarshal(get(t, server, "/status").Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	warnings := strings.Join(response.Warnings, " | ")
	if !strings.Contains(warnings, "Camera: disconnected — No cameras available!") {
		t.Errorf("/status warnings %q are missing the camera", warnings)
	}
	if !strings.Contains(get(t, server, "/").Body.String(), "Camera: disconnected") {
		t.Error("the dashboard does not warn about the disconnected camera")
	}
	if code := get(t, server, "/camera/live.jpg").Code; code != http.StatusServiceUnavailable {
		t.Errorf("live view of a disconnected camera returned %d, want 503", code)
	}
}

func TestDisabledCameraRaisesNoWarning(t *testing.T) {
	server := newTestServer(t)
	server.SetCamera(camera.New(nil, nil, false, time.Second, time.Minute))

	var response statusResponse
	if err := json.Unmarshal(get(t, server, "/status").Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(response.Warnings, " | "), "Camera") {
		t.Errorf("a disabled camera was reported as a fault: %v", response.Warnings)
	}
	if body := get(t, server, "/camera").Body.String(); !strings.Contains(body, "Camera capture is turned off") {
		t.Error("the camera page does not explain that capture is off")
	}
}

// The camera reuses the sensors' status vocabulary, so the two must not drift.
func TestCameraStatusStringsMatchSensors(t *testing.T) {
	if camera.StatusOK != statusOK || camera.StatusWarning != statusWarning ||
		camera.StatusDisconnected != statusDisconnected {
		t.Error("camera status constants have drifted from the sensor ones")
	}
}

func TestCameraIntervalIsEditableOnTheConfigPage(t *testing.T) {
	server, cam := newCameraTestServer(t)
	server.settings.camera = cam

	if !strings.Contains(get(t, server, "/config").Body.String(), `name="camera_s"`) {
		t.Fatal("the config page has no timelapse interval field")
	}

	form := strings.NewReader("on=06:30&off=22:15&dht_s=90&light_s=45&spectrum_s=300&soil_s=600&history_s=120&camera_s=300")
	request := httptest.NewRequest(http.MethodPost, "/config", form)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("POST /config returned %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := cam.Interval(); got != 5*time.Minute {
		t.Errorf("camera interval = %v, want 5m", got)
	}
}

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{0: "0 B", 900: "900 B", 2048: "2 kB", 5 << 20: "5.0 MB", 3 << 30: "3.0 GB"}
	for size, want := range cases {
		if got := humanBytes(size); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", size, got, want)
		}
	}
}
