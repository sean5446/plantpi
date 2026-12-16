package main

import (
	"context"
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
		DHT: 2, Light: 2, Spectrum: 2, Soil: 2, History: 2, Camera: 2,
	}, nil, sensor, timer, nil)
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	soil, err := parseSoilConfig("Plant A,Plant B,Plant C,Plant D", "", "")
	if err != nil {
		t.Fatal(err)
	}
	plug := NewPlugController(NewDemoPlugDriver(), "Demo WeMo Switch")
	sensor := NewSensor(NewDemoSampler(soil, true), soil)
	sensor.SampleNow()
	timer := NewTimer(plug)
	server, err := NewServer(sensor, plug, timer, nil, logging.NewBuffer(10), testSettings(sensor, timer), true)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func TestConnectionBadgeWording(t *testing.T) {
	cases := []struct {
		status string
		class  string
		label  string
	}{
		{statusOK, "connected", "VEML7700 \u2014 connected"},
		{statusWarning, "warning", "VEML7700 \u2014 not responding, showing its last reading"},
		{statusDisconnected, "disconnected", "VEML7700 \u2014 disconnected"},
		{"", "disconnected", "VEML7700 \u2014 disconnected"},
	}
	for _, tc := range cases {
		got := connectionBadge("VEML7700", tc.status)
		if got.Class != tc.class || got.Label != tc.label || got.Glyph == "" {
			t.Errorf("connectionBadge(%q) = %+v", tc.status, got)
		}
	}
	if got := connectionSummary(statusOK); got.Label != "Every sensor is connected" {
		t.Errorf("ok summary = %+v", got)
	}
	if got := connectionSummary(statusWarning); got.Label != "At least one sensor is not responding" {
		t.Errorf("warning summary = %+v", got)
	}
	if got := connectionSummary(statusDisconnected); got.Label != "No sensors are responding" {
		t.Errorf("disconnected summary = %+v", got)
	}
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
	if len(response.Sensor.Bands) != len(spectralBands) {
		t.Fatalf("got %d aggregated spectrum bands, want %d", len(response.Sensor.Bands), len(spectralBands))
	}
	for i, band := range response.Sensor.Bands {
		if band.Label != spectralBands[i].Label {
			t.Errorf("band %d label = %q, want %q", i, band.Label, spectralBands[i].Label)
		}
		if band.Share < 0 || band.Share > 100 {
			t.Errorf("band %q share %v out of range", band.Label, band.Share)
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
		"<h3>Spectrum ", "Grow light", "class=\"band", "Needs attention",
		`<details class="banner warn">`, "2 issues</summary>",
		"style=\"height:", "background:",
		"class=\"raw-spectrum\"", "class=\"raw-band", "nm ·",
		"<h3>Light</h3>", "<h3>Climate</h3>", "<h3>Moisture</h3>",
		"Plant A", "Plant D", "Probe details",
		`<nav class="tabs"`, "Debug endpoints",
		"<h2>Sensors ", "At least one sensor is not responding",
		"VEML7700 \u2014 connected", "Air sensor \u2014 connected",
		"ADS1115 AIN2 \u2014 disconnected",
		"●", "◐", "○",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if strings.Contains(body, ">ok<") || strings.Contains(body, "Conditions") {
		t.Error("dashboard still shows raw sensor status as a condition")
	}
	if strings.Contains(body, ">Connected<") || strings.Contains(body, "What plants get") {
		t.Error("dashboard still repeats the status word next to every dot")
	}
	if strings.Contains(body, "Powered through") {
		t.Error("dashboard still shows the underlying plug device")
	}
	for _, want := range []string{"/history?metric=temp", "/history?view=moisture", "/settings"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing link %q", want)
		}
	}
	if strings.Contains(body, `action="/timer"`) {
		t.Error("dashboard still has the schedule form; it belongs on /settings")
	}
}

func TestSettingsPageUpdatesSettings(t *testing.T) {
	server := newTestServer(t)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/settings", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /settings returned %d", recorder.Code)
	}
	if body := recorder.Body.String(); !strings.Contains(body, `action="/settings"`) || !strings.Contains(body, `name="dht_s"`) {
		t.Error("settings form is missing schedule or interval fields")
	}

	form := url.Values{
		"enabled": {"on"}, "on": {"06:30"}, "off": {"22:15"},
		"dht_s": {"90"}, "light_s": {"45"}, "spectrum_s": {"300"},
		"soil_s": {"600"}, "history_s": {"120"}, "camera_s": {"900"},
	}
	recorder = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("POST /settings returned %d: %s", recorder.Code, recorder.Body.String())
	}

	st := server.settings.Get()
	if !st.Enabled || st.On != "06:30" || st.Off != "22:15" || st.DHT != 90 || st.History != 120 || st.Camera != 900 {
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
	request := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("POST /settings returned %d", recorder.Code)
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
		{"/settings", "Settings"},
		{"/camera", "Camera"},
	}
	for _, page := range pages {
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, page.path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", page.path, recorder.Code)
		}
		body := recorder.Body.String()
		for _, tab := range []string{"Dashboard", "History", "Camera", "Settings"} {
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
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/settings?lines=1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/settings returned %d", recorder.Code)
	}
	if ct := recorder.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content type = %q", ct)
	}
	body := recorder.Body.String()
	for _, want := range []string{`<nav class="tabs"`, `href="/settings" class="active"`, "/logs.txt", "second line", `name="dht_s"`} {
		if !strings.Contains(body, want) {
			t.Errorf("/settings missing %q", want)
		}
	}
	if strings.Contains(body, "first line") {
		t.Error("/settings showed more log lines than requested")
	}
}

// The tabs were two pages until recently, and both addresses were in the
// README and in anyone's bookmarks, so they still have to land somewhere.
func TestOldConfigAndLogsPathsRedirect(t *testing.T) {
	server := newTestServer(t)
	for _, tc := range []struct{ method, path, want string }{
		{http.MethodGet, "/config", "/settings"},
		{http.MethodPost, "/config", "/settings"},
		{http.MethodGet, "/logs", "/settings"},
		{http.MethodGet, "/logs?lines=50", "/settings?lines=50"},
	} {
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
		if recorder.Code != http.StatusFound {
			t.Errorf("%s %s returned %d, want %d", tc.method, tc.path, recorder.Code, http.StatusFound)
		}
		if got := recorder.Header().Get("Location"); got != tc.want {
			t.Errorf("%s %s redirected to %q, want %q", tc.method, tc.path, got, tc.want)
		}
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
	// A reading only counts once its sensor has answered, so mark it good:
	// a snapshot holding a temperature it never read cannot happen in practice.
	markOK(&snap.DHTOK, &snap.DHTError, &snap.dhtLastGood, time.Now())
	markOK(&snap.VEMLOK, &snap.VEMLError, &snap.vemlLastGood, time.Now())
	if err := history.Save(persistReading(snap, PlugSnapshot{})); err != nil {
		t.Fatal(err)
	}

	sensor := NewSensor(NewDemoSampler(soil, false), soil)
	plug := NewPlugController(NewDemoPlugDriver(), "Demo WeMo Switch")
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
	for _, want := range []string{
		"Climate history", `id="history-chart"`, `id="chart-data"`,
		`/static/chart.umd.min.js`, `/static/history-chart.js`,
		`"label":"Temperature"`, `"label":"Humidity"`,
		`"unit":"°F"`, `"unit":"%"`,
		"summary", "Latest", "Min", "Max", "Avg",
		`class="active"`, "Range", "24 hours",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("history page missing %q", want)
		}
	}
	if strings.Contains(body, "Recent readings") {
		t.Error("history page still renders the redundant readings table")
	}
}

func TestHistoryPageSpectrumAndRanges(t *testing.T) {
	history, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	soil, err := parseSoilConfig("Plant A", "", "")
	if err != nil {
		t.Fatal(err)
	}
	snap := initialSensorSnapshot(soil)
	snap.Channels = make([]uint16, len(as7343ChannelNames))
	for i := range snap.Channels {
		snap.Channels[i] = uint16(100 + i)
	}
	snap.ASOK = true
	markOK(&snap.ASOK, &snap.ASError, &snap.asLastGood, time.Now())
	if err := history.Save(persistReading(snap, PlugSnapshot{})); err != nil {
		t.Fatal(err)
	}

	sensor := NewSensor(NewDemoSampler(soil, false), soil)
	plug := NewPlugController(NewDemoPlugDriver(), "Demo WeMo Switch")
	timer := NewTimer(plug)
	server, err := NewServer(sensor, plug, timer, history, logging.NewBuffer(10), testSettings(sensor, timer), true)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/history?view=spectrum&range=7d", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("/history?view=spectrum returned %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		"Spectrum history", `"label":"Blue"`, `"label":"Far-red"`,
		`"range":"7d"`, `>7 days</a>`, `class="active"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("spectrum history missing %q", want)
		}
	}
	for _, band := range spectralBands {
		if !strings.Contains(body, band.Label) {
			t.Errorf("spectrum history missing band %q", band.Label)
		}
	}
}

func TestStaticChartAssets(t *testing.T) {
	server := newTestServer(t)
	for _, path := range []string{"/static/chart.umd.min.js", "/static/history-chart.js"} {
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Errorf("GET %s returned %d", path, recorder.Code)
		}
		if recorder.Body.Len() == 0 {
			t.Errorf("GET %s returned an empty body", path)
		}
	}
}

// "switching to" should only appear when something is actually driving the
// light, and only while the plug has not caught up yet.
func TestGrowLightDesiredOnlyShownOnMismatch(t *testing.T) {
	server := newTestServer(t)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	body := recorder.Body.String()
	if strings.Contains(body, "switching to —") {
		t.Error("an idle schedule should not claim to be switching to a placeholder")
	}

	// Force the light on: the plug has not been asked yet, so the dashboard
	// should say where it is heading.
	value := true
	server.timer.SetManual(&value)
	recorder = httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	body = recorder.Body.String()
	if !strings.Contains(body, "manual override") {
		t.Error("dashboard should report the manual override")
	}

	// Once the plug matches, the extra wording goes away again.
	if err := server.plug.Set(context.Background(), true); err != nil {
		t.Fatalf("Set: %v", err)
	}
	recorder = httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if strings.Contains(recorder.Body.String(), "switching to") {
		t.Error("no mismatch left, so nothing should be switching")
	}
}

// The camera reports an empty status when capture is turned off, and
// -camera=false must not make the whole system read as a fault.
func TestOverallStatusIgnoresDisabledHardware(t *testing.T) {
	cases := []struct {
		name   string
		states []string
		want   string
	}{
		{"camera off", []string{statusOK, statusOK, ""}, statusOK},
		{"one dead beside a live one", []string{statusOK, statusDisconnected, ""}, statusWarning},
		{"nothing has answered yet", []string{statusConnecting, statusConnecting, ""}, statusConnecting},
		{"everything dead", []string{statusDisconnected, statusDisconnected, ""}, statusDisconnected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := overallStatus(tc.states...); got != tc.want {
				t.Fatalf("overallStatus(%q) = %q, want %q", tc.states, got, tc.want)
			}
		})
	}
}
