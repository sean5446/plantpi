package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	soil, err := parseSoilConfig("Plant A,Plant B,Plant C,Plant D", "", "")
	if err != nil {
		t.Fatal(err)
	}
	plug := NewDemoPlug()
	sensor := NewSensor(NewDemoSampler(soil, true), soil)
	sensor.SampleNow()
	server, err := NewServer(sensor, plug, NewTimer(plug), nil, newLogBuffer(10), true)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func TestStatusIncludesDashboardData(t *testing.T) {
	server := newTestServer(t)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/status", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/status returned %d", recorder.Code)
	}

	var response statusResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}

	if response.Host == "" {
		t.Error("host is empty")
	}
	if !response.Demo {
		t.Error("demo flag is false")
	}
	if response.Status != statusWarning {
		t.Errorf("overall status = %q, want warning", response.Status)
	}

	warnings := strings.Join(response.Warnings, " | ")
	for _, want := range []string{"Plant C: disconnected", "Plant D: warning"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings %q missing %q", warnings, want)
		}
	}

	if len(response.Sensor.Soil) != 4 {
		t.Errorf("got %d soil readings, want 4", len(response.Sensor.Soil))
	}
	if len(response.Sensor.Spectrum) != 12 {
		t.Fatalf("got %d spectrum bands, want 12", len(response.Sensor.Spectrum))
	}
	for i, band := range response.Sensor.Spectrum {
		if i > 0 && band.Wavelength <= response.Sensor.Spectrum[i-1].Wavelength {
			t.Errorf("band %d wavelength %d is out of order", i, band.Wavelength)
		}
		if band.Channel < 0 || band.Channel >= len(response.Sensor.Channels) {
			t.Fatalf("band %q channel %d out of range", band.Name, band.Channel)
		}
		if band.Value != response.Sensor.Channels[band.Channel] {
			t.Errorf("band %q counts %d != raw channel %d", band.Name, band.Value, response.Sensor.Channels[band.Channel])
		}
		if band.Percent < 0 || band.Percent > 100 {
			t.Errorf("band %q relative_pct %v out of range", band.Name, band.Percent)
		}
		if band.Visible != (band.Wavelength <= 700) {
			t.Errorf("band %q visible flag is wrong", band.Name)
		}
	}
}

func TestDashboardRendersSpectrumAndGrowLight(t *testing.T) {
	server := newTestServer(t)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET / returned %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		"Light spectrum", "Grow light", "class=\"band", "Needs attention",
		"style=\"height:", "background:",
		"<h3>Light</h3>", "<h3>Climate</h3>", "<h3>Moisture</h3>",
		"Plant A", "Plant D", "Probe details",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if strings.Contains(body, "Powered through") {
		t.Error("dashboard still shows the underlying plug device")
	}
	for _, want := range []string{"/history?metric=temp", "/history?metric=soil:Plant%20A", "/logs"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing link %q", want)
		}
	}
}

func TestLogsEndpoint(t *testing.T) {
	logs := newLogBuffer(10)
	_, _ = logs.Write([]byte("first line\nsecond line\n"))
	server, err := NewServer(nil, nil, nil, nil, logs, true)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/logs?lines=1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/logs returned %d", recorder.Code)
	}
	if body := recorder.Body.String(); !strings.Contains(body, "second line") || strings.Contains(body, "first line") {
		t.Errorf("unexpected log tail: %q", body)
	}
	if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("content type = %q", recorder.Header().Get("Content-Type"))
	}
}

func TestHistoryPage(t *testing.T) {
	soil, err := parseSoilConfig("Plant A", "", "")
	if err != nil {
		t.Fatal(err)
	}
	history, err := openStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	snap := initialSensorSnapshot(soil)
	snap.TemperatureF = 71.8
	if err := history.Save(snap, PlugSnapshot{}); err != nil {
		t.Fatal(err)
	}

	sensor := NewSensor(NewDemoSampler(soil, false), soil)
	server, err := NewServer(sensor, NewDemoPlug(), NewTimer(NewDemoPlug()), history, newLogBuffer(10), true)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/history?metric=temp", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/history returned %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{"Temperature history", "<svg", "Recent readings", "71.8"} {
		if !strings.Contains(body, want) {
			t.Errorf("history page missing %q", want)
		}
	}
}
