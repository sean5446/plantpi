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
