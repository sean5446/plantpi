package main

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
	"time"
)

// renderIndex runs the real dashboard template over a crafted view, so these
// assertions are about the page the user sees rather than the helper alone.
func renderIndex(t *testing.T, view pageView) string {
	t.Helper()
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
		t.Fatalf("parsing templates: %v", err)
	}
	var out bytes.Buffer
	if err := tmpl.ExecuteTemplate(&out, "index.html", view); err != nil {
		t.Fatalf("rendering: %v", err)
	}
	return out.String()
}

func airView(ok bool, lastGood *time.Time) pageView {
	return pageView{
		Active: "dashboard",
		Sensor: SensorSnapshot{
			TemperatureF: 69.1,
			HumidityPct:  37.2,
			DHTOK:        ok,
			DHTStatus:    statusWarning,
			DHTLastGood:  lastGood,
			VPDkPa:       1.52,
		},
	}
}

// The regression: a single failed poll blanked the card, roughly 55 times a
// day, while the dot beside it claimed it was showing the last reading.
func TestDashboardKeepsTheReadingThroughAFailedPoll(t *testing.T) {
	recent := time.Now().Add(-45 * time.Second)
	page := renderIndex(t, airView(false, &recent))

	for _, want := range []string{"69.1 °F", "37.2 %", `class="value stale"`, "just now"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not contain %q", want)
		}
	}
	// And the VPD gauge stays up rather than collapsing to a dash.
	if !strings.Contains(page, "vpd-verdict") {
		t.Error("the VPD gauge vanished on a failed poll")
	}
	if strings.Contains(page, "&amp;deg;") {
		t.Error("the degree sign was emitted as an escaped HTML entity")
	}
}

func TestDashboardPrintsPlainlyWhenTheSensorIsHealthy(t *testing.T) {
	now := time.Now()
	page := renderIndex(t, airView(true, &now))
	if !strings.Contains(page, "69.1 °F") {
		t.Error("the temperature is missing")
	}
	if strings.Contains(page, `class="value stale"`) {
		t.Error("a good reading was marked stale")
	}
	if strings.Contains(page, "just now") {
		t.Error("a good reading should carry no age")
	}
}

// Past the window, and for a sensor that has never answered, a dash is the
// honest answer: there is nothing trustworthy to show.
func TestDashboardGivesUpOnAnOldReading(t *testing.T) {
	long := time.Now().Add(-airStaleAfter - time.Minute)
	page := renderIndex(t, airView(false, &long))
	if strings.Contains(page, "69.1 °F") {
		t.Error("a reading past the stale window is still being shown")
	}
	if !strings.Contains(page, "&mdash;") && !strings.Contains(page, "—") {
		t.Error("expected a dash")
	}
}

func TestDashboardShowsADashWhenNothingWasEverRead(t *testing.T) {
	page := renderIndex(t, airView(false, nil))
	if strings.Contains(page, "69.1 °F") {
		t.Error("a sensor that never answered must not print a number")
	}
}
