package main

import (
	"testing"
	"time"
)

func TestParseClock(t *testing.T) {
	for _, text := range []string{"06:00", "06:00:00", " 18:30 "} {
		if _, err := parseClock(text); err != nil {
			t.Fatalf("parseClock(%q): %v", text, err)
		}
	}
	if _, err := parseClock("25:00"); err == nil {
		t.Fatal("expected invalid time to fail")
	}
}

func TestInWindowOvernight(t *testing.T) {
	loc := time.FixedZone("test", 0)
	on, _ := parseClock("22:00")
	off, _ := parseClock("06:00")

	cases := map[string]bool{
		"2026-11-22T05:59:00Z": true,
		"2026-11-22T06:00:00Z": false,
		"2026-11-22T21:59:00Z": false,
		"2026-11-22T22:00:00Z": true,
		"2026-11-23T02:00:00Z": true,
	}
	for stamp, want := range cases {
		at, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			t.Fatal(err)
		}
		at = at.In(loc)
		if got := inWindow(at, on, off); got != want {
			t.Errorf("inWindow(%s) = %t, want %t", stamp, got, want)
		}
	}
}

func TestInWindowSameDay(t *testing.T) {
	loc := time.FixedZone("test", 0)
	on, _ := parseClock("18:00")
	off, _ := parseClock("23:00")

	cases := map[string]bool{
		"2026-11-22T17:59:00Z": false,
		"2026-11-22T18:00:00Z": true,
		"2026-11-22T22:59:00Z": true,
		"2026-11-22T23:00:00Z": false,
		"2026-11-23T01:00:00Z": false,
	}
	for stamp, want := range cases {
		at, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			t.Fatal(err)
		}
		at = at.In(loc)
		if got := inWindow(at, on, off); got != want {
			t.Errorf("inWindow(%s) = %t, want %t", stamp, got, want)
		}
	}
}

func TestNextTransition(t *testing.T) {
	loc := time.FixedZone("test", 0)
	on, _ := parseClock("22:00")
	off, _ := parseClock("06:00")
	now := time.Date(2026, 11, 22, 23, 30, 0, 0, loc)

	next, nextOn := nextTransition(now, on, off)
	want := time.Date(2026, 11, 23, 6, 0, 0, 0, loc)
	if !next.Equal(want) || nextOn {
		t.Fatalf("nextTransition = %s (%t), want %s (off)", next, nextOn, want)
	}
}

func TestSoilMoisturePercent(t *testing.T) {
	if got := soilMoisturePercent(1.5); got != 50 {
		t.Fatalf("soilMoisturePercent(1.5) = %v, want 50", got)
	}
	if got := soilMoisturePercent(4.0); got != 100 {
		t.Fatalf("soilMoisturePercent(4.0) = %v, want 100", got)
	}
	if got := soilMoisturePercent(-1); got != 0 {
		t.Fatalf("soilMoisturePercent(-1) = %v, want 0", got)
	}
}

// The timelapse is gated on the light schedule rather than on the plug's
// actual state, so an unreachable plug cannot stall it indefinitely.
func TestGrowLightGateFollowsTheSchedule(t *testing.T) {
	timer := NewTimer(NewPlugController(NewDemoPlugDriver(), "Demo"))
	gate := growLightGate(timer)

	// No schedule and no override: plantpi has no opinion about the light, so
	// it is in no position to call the room dark.
	if capture, why := gate(); !capture {
		t.Errorf("gate refused a frame with no schedule in force: %q", why)
	}

	off := false
	timer.SetManual(&off)
	capture, why := gate()
	if capture {
		t.Error("gate allowed a frame with the lights forced off")
	}
	if why == "" {
		t.Error("gate gave no reason for skipping, so the log says nothing useful")
	}

	on := true
	timer.SetManual(&on)
	if capture, why := gate(); !capture {
		t.Errorf("gate refused a frame with the lights forced on: %q", why)
	}

	timer.SetManual(nil)
	if err := timer.SetWindow(true, "00:00", "23:59"); err != nil {
		t.Fatal(err)
	}
	if capture, why := gate(); !capture {
		t.Errorf("gate refused a frame inside the lit window: %q", why)
	}

	// A one-minute window that has almost certainly passed or not yet come.
	stamp := time.Now().Add(90 * time.Minute)
	if err := timer.SetWindow(true, stamp.Format("15:04"), stamp.Add(time.Minute).Format("15:04")); err != nil {
		t.Fatal(err)
	}
	if capture, _ := gate(); capture {
		t.Error("gate allowed a frame outside the lit window")
	}
}
