package main

import (
	"strings"
	"testing"
	"time"
)

// The bug: the AM2302 misses a few percent of reads, and the dashboard
// blanked temperature, humidity and VPD on every one of them -- about 55
// times a day -- while the status dot beside it said "showing its last
// reading". The reading was in the snapshot the whole time.
func TestAFailedPollKeepsShowingTheLastReading(t *testing.T) {
	justNow := time.Now().Add(-40 * time.Second)
	got := airReading(false, &justNow, 69.1, "°F", 1)
	if !got.Present {
		t.Fatal("a reading 40 seconds old should still be shown, not blanked")
	}
	if !got.Stale {
		t.Error("it should be marked as remembered rather than fresh")
	}
	if got.Text != "69.1 °F" {
		t.Errorf("text = %q, want the last good reading", got.Text)
	}
	if got.Ago != "just now" {
		t.Errorf("age = %q, want \"just now\"", got.Ago)
	}
}

func TestAFreshReadingIsNotMarkedStale(t *testing.T) {
	now := time.Now()
	got := airReading(true, &now, 69.1, "°F", 1)
	if !got.Present || got.Stale || got.Ago != "" {
		t.Errorf("a good read should print plainly, got %+v", got)
	}
}

// Past the window the sensor is not unlucky, it is gone, and a remembered
// number would misinform.
func TestAnOldReadingIsGivenUpOn(t *testing.T) {
	long := time.Now().Add(-airStaleAfter - time.Minute)
	stale := airReading(false, &long, 69.1, "°F", 1)
	if stale.Present {
		t.Error("a reading past the stale window should not be shown")
	}
	if stale.Text != "\u2014" {
		t.Errorf("text = %q, want a dash", stale.Text)
	}
}

func TestASensorThatNeverAnsweredShowsADash(t *testing.T) {
	got := airReading(false, nil, 0, "°F", 1)
	if got.Present || got.Stale {
		t.Errorf("nothing has ever been read, got %+v", got)
	}
	if got.Text != "\u2014" {
		t.Errorf("text = %q, want a dash", got.Text)
	}
}

// The boundary belongs to the side that still shows the reading.
func TestTheStaleWindowBoundary(t *testing.T) {
	for _, c := range []struct {
		age   time.Duration
		shown bool
	}{
		{0, true},
		{airStaleAfter - time.Second, true},
		{airStaleAfter + time.Second, false},
		{time.Hour, false},
	} {
		when := time.Now().Add(-c.age)
		if got := airReading(false, &when, 69.1, "°F", 1).Present; got != c.shown {
			t.Errorf("age %v: shown = %v, want %v", c.age, got, c.shown)
		}
	}
}

func TestHumanAgeReadsLikeAPerson(t *testing.T) {
	for _, c := range []struct {
		age  time.Duration
		want string
	}{
		{10 * time.Second, "just now"},
		{90 * time.Second, "1 min ago"},
		{4 * time.Minute, "4 min ago"},
	} {
		if got := humanAge(c.age); got != c.want {
			t.Errorf("%v: got %q, want %q", c.age, got, c.want)
		}
	}
}

// The page must not print a raw HTML entity where the degree sign belongs:
// Text goes through {{.Text}}, which escapes, so "&deg;F" would reach the
// reader literally.
func TestTheUnitIsNotAnHTMLEntity(t *testing.T) {
	now := time.Now()
	if got := airReading(true, &now, 69.1, "°F", 1).Text; strings.Contains(got, "&") {
		t.Errorf("text %q carries an HTML entity; it is escaped on the way out", got)
	}
}
