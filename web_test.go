package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plantpi/internal/logging"
	"plantpi/internal/store"
)

func testSettings(sensor *Sensor, timer *Timer) *settingsManager {
	return newSettingsManager(Settings{
		On: "18:00", Off: "23:00",
		DHT: 2, Light: 2, Spectrum: 2, Soil: 2, History: 2,
	}, nil, sensor, timer)
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	soil, err := parseSoilConfig("Plant A,Plant B,Plant C,Plant D", "", "")
	if err != nil {
		t.Fatal(err)
	}
	plug := NewDemoPlug()
	sensor := NewSensor(NewDemoSampler(soil, true), soil)
	sensor.SampleNow()
	timer := NewTimer(plug)
	server, err := NewServer(sensor, plug, timer, nil, logging.NewBuffer(10), testSettings(sensor, timer), true)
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
		`<details class="banner warn">`, "2 issues</summary>",
		"style=\"height:", "background:",
		"<h3>Light</h3>", "<h3>Climate</h3>", "<h3>Moisture</h3>",
		"Plant A", "Plant D", "Probe details",
		"<h1>plantpi</h1>", "Debug endpoints",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if strings.Contains(body, "Powered through") {
		t.Error("dashboard still shows the underlying plug device")
	}
	for _, want := range []string{"/history?metric=temp", "/history?metric=soil:Plant%20A", "/logs", "/config"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing link %q", want)
		}
	}
	if strings.Contains(body, `action="/timer"`) {
		t.Error("dashboard still has the schedule form; it belongs on /config")
	}
}

func TestConfigPageUpdatesSettings(t *testing.T) {
	server := newTestServer(t)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/config", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /config returned %d", recorder.Code)
	}
	if body := recorder.Body.String(); !strings.Contains(body, `action="/config"`) || !strings.Contains(body, `name="dht_s"`) {
		t.Error("config form is missing schedule or interval fields")
	}

	form := url.Values{
		"enabled": {"on"}, "on": {"06:30"}, "off": {"22:15"},
		"dht_s": {"90"}, "light_s": {"45"}, "spectrum_s": {"300"},
		"soil_s": {"600"}, "history_s": {"120"},
	}
	recorder = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/config", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("POST /config returned %d: %s", recorder.Code, recorder.Body.String())
	}

	st := server.settings.Get()
	if !st.Enabled || st.On != "06:30" || st.Off != "22:15" || st.DHT != 90 || st.History != 120 {
		t.Errorf("settings were not applied: %+v", st)
	}
	if got := server.sensor.(*Sensor).Intervals().DHT; got != 90*time.Second {
		t.Errorf("sensor DHT interval = %v, want 90s", got)
	}
	if got := server.timer.Snapshot().On; got != "06:30" {
		t.Errorf("timer on time = %q, want 06:30", got)
	}
}

func TestConfigPageRejectsBadInput(t *testing.T) {
	server := newTestServer(t)
	form := url.Values{
		"on": {"18:00"}, "off": {"23:00"},
		"dht_s": {"1"}, "light_s": {"45"}, "spectrum_s": {"300"},
		"soil_s": {"600"}, "history_s": {"120"},
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/config", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("POST /config returned %d", recorder.Code)
	}
	if location := recorder.Header().Get("Location"); !strings.Contains(location, "err=") {
		t.Errorf("expected an error redirect, got %q", location)
	}
}

func TestNavigationTabs(t *testing.T) {
	server := newTestServer(t)
	pages := []struct {
		path   string
		active string
	}{
		{"/", "Dashboard"},
		{"/history?metric=temp", "History"},
		{"/config", "Config"},
		{"/logs", "Logs"},
	}
	for _, page := range pages {
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, page.path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", page.path, recorder.Code)
		}
		body := recorder.Body.String()
		for _, tab := range []string{"Dashboard", "History", "Config", "Logs"} {
			if !strings.Contains(body, ">"+tab+"</a>") {
				t.Errorf("%s missing tab %q", page.path, tab)
			}
		}
		want := `class="active" aria-current="page">` + page.active + "</a>"
		if !strings.Contains(body, want) {
			t.Errorf("%s missing active tab %q", page.path, page.active)
		}
	}
}

func TestLogsPageAndTextEndpoint(t *testing.T) {
	logs := logging.NewBuffer(10)
	_, _ = logs.Write([]byte("first line\nsecond line\n"))
	server, err := NewServer(nil, nil, nil, nil, logs, testSettings(nil, nil), true)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/logs.txt?lines=1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/logs.txt returned %d", recorder.Code)
	}
	if body := recorder.Body.String(); !strings.Contains(body, "second line") || strings.Contains(body, "first line") {
		t.Errorf("unexpected raw log tail: %q", body)
	}
	if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("content type = %q", recorder.Header().Get("Content-Type"))
	}

	recorder = httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/logs?lines=1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/logs returned %d", recorder.Code)
	}
	if ct := recorder.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content type = %q", ct)
	}
	body := recorder.Body.String()
	for _, want := range []string{`<nav class="tabs"`, `href="/logs" class="active"`, "/logs.txt", "second line"} {
		if !strings.Contains(body, want) {
			t.Errorf("/logs missing %q", want)
		}
	}
	if strings.Contains(body, "first line") {
		t.Error("/logs showed more lines than requested")
	}
}

func TestHistoryPage(t *testing.T) {
	soil, err := parseSoilConfig("Plant A", "", "")
	if err != nil {
		t.Fatal(err)
	}
	history, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	snap := initialSensorSnapshot(soil)
	snap.TemperatureF = 71.8
	if err := history.Save(persistReading(snap, PlugSnapshot{})); err != nil {
		t.Fatal(err)
	}

	sensor := NewSensor(NewDemoSampler(soil, false), soil)
	plug := NewDemoPlug()
	timer := NewTimer(plug)
	server, err := NewServer(sensor, plug, timer, history, logging.NewBuffer(10), testSettings(sensor, timer), true)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/history?metric=temp", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/history returned %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{"Temperature history", "<svg", `class="line"`, "<h3>Climate</h3>", "<h3>Light</h3>", "<h3>Moisture</h3>", "<h3>Grow light</h3>", `class="active"`} {
		if !strings.Contains(body, want) {
			t.Errorf("history page missing %q", want)
		}
	}
	if strings.Contains(body, "Recent readings") || strings.Contains(body, "<table") {
		t.Error("history page still renders the redundant readings table")
	}
}
