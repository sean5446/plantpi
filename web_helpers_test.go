package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func boolPtr(v bool) *bool { return &v }

// fakePlug records nothing and always succeeds: these tests are about what the
// timer remembers, not about the hardware it drives.
type fakePlug struct {
	mu sync.Mutex
	on bool
}

func (f *fakePlug) Connect(context.Context) {}
func (f *fakePlug) State(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on, nil
}
func (f *fakePlug) Set(_ context.Context, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.on = on
	return nil
}
func (f *fakePlug) Snapshot() PlugSnapshot { return PlugSnapshot{Status: statusOK} }

// The override that prompted this: the lights were forced off at 23:17 and the
// 05:00 start never ran, because an override outranks the schedule and nothing
// on the page said so loudly enough.
func TestOverrideNoticeNamesStateAgeAndTheWayOut(t *testing.T) {
	since := time.Date(2026, 12, 15, 23, 17, 0, 0, time.UTC)
	now := time.Date(2026, 12, 16, 6, 29, 0, 0, time.UTC)
	notice := overrideNotice(TimerSnapshot{
		Enabled: true, On: "05:00", Off: "17:00",
		Manual: boolPtr(false), ManualSince: &since,
	}, now)

	for _, want := range []string{"OFF", "schedule is paused", "11:17 PM", "7h 12m", "Resume schedule", "05:00-17:00"} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice missing %q:\n%s", want, notice)
		}
	}
}

func TestOverrideNoticeEmptyWhenScheduleIsInCharge(t *testing.T) {
	if notice := overrideNotice(TimerSnapshot{Enabled: true, On: "05:00", Off: "17:00"}, time.Now()); notice != "" {
		t.Errorf("want no notice while the schedule runs, got %q", notice)
	}
}

// Without a timestamp the notice must still say the schedule is paused; the
// age is the nice-to-have, the pause is the point.
func TestOverrideNoticeSurvivesAMissingTimestamp(t *testing.T) {
	notice := overrideNotice(TimerSnapshot{Manual: boolPtr(true)}, time.Now())
	if !strings.Contains(notice, "ON") || !strings.Contains(notice, "paused") {
		t.Errorf("notice = %q", notice)
	}
	if strings.Contains(notice, "ago") {
		t.Errorf("notice invented an age: %q", notice)
	}
}

func TestBuildWarningsPutsTheOverrideFirst(t *testing.T) {
	snap := SensorSnapshot{Status: statusOK, DHTStatus: statusDisconnected, DHTError: "checksum"}
	warnings := buildWarnings(snap, PlugSnapshot{Status: statusOK},
		TimerSnapshot{Enabled: true, On: "05:00", Off: "17:00", Manual: boolPtr(false)})

	if len(warnings) < 2 {
		t.Fatalf("want the override alongside the sensor warning, got %v", warnings)
	}
	if !strings.Contains(warnings[0], "Manual override") {
		t.Errorf("override should outrank a noisy sensor, got %q first", warnings[0])
	}
}

func TestHumanSince(t *testing.T) {
	for _, c := range []struct {
		in   time.Duration
		want string
	}{
		{30 * time.Second, "moments"},
		{5 * time.Minute, "5 min"},
		{90 * time.Minute, "1h 30m"},
		{3 * time.Hour, "3h"},
		{72 * time.Hour, "3 days"},
	} {
		if got := humanSince(c.in); got != c.want {
			t.Errorf("humanSince(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Pressing the same button twice should not make a nine-hour override look new.
func TestSetManualKeepsTheOriginalOverrideTime(t *testing.T) {
	timer := NewTimer(&fakePlug{})
	timer.SetManual(boolPtr(false))
	first := timer.Snapshot().ManualSince
	if first == nil {
		t.Fatal("no override timestamp recorded")
	}
	time.Sleep(2 * time.Millisecond)
	timer.SetManual(boolPtr(false))
	if second := timer.Snapshot().ManualSince; !second.Equal(*first) {
		t.Errorf("re-pressing off moved the clock: %s -> %s", first, second)
	}

	// Switching to the other state is a new override, so it restarts.
	timer.SetManual(boolPtr(true))
	if third := timer.Snapshot().ManualSince; !third.After(*first) {
		t.Errorf("forcing the other way should restart the clock, got %s", third)
	}

	timer.SetManual(nil)
	if cleared := timer.Snapshot().ManualSince; cleared != nil {
		t.Errorf("resume left a timestamp behind: %s", cleared)
	}
}
