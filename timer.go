package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type clock struct {
	hour   int
	minute int
}

func (c clock) String() string {
	return fmt.Sprintf("%02d:%02d", c.hour, c.minute)
}

func parseClock(value string) (clock, error) {
	value = strings.TrimSpace(value)
	for _, layout := range []string{"15:04", "15:04:05"} {
		if t, err := time.Parse(layout, value); err == nil {
			return clock{hour: t.Hour(), minute: t.Minute()}, nil
		}
	}
	return clock{}, fmt.Errorf("invalid time %q, use HH:MM", value)
}

func (c clock) onDate(t time.Time) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, c.hour, c.minute, 0, 0, t.Location())
}

func between(t, start, end time.Time) bool {
	return !t.Before(start) && t.Before(end)
}

// inWindow handles both same-day windows (18:00-23:00) and windows that cross
// midnight (22:00-06:00).
func inWindow(now time.Time, on, off clock) bool {
	onToday := on.onDate(now)
	offToday := off.onDate(now)
	if !offToday.After(onToday) {
		offToday = offToday.AddDate(0, 0, 1)
	}
	if between(now, onToday, offToday) {
		return true
	}
	return between(now, onToday.AddDate(0, 0, -1), offToday.AddDate(0, 0, -1))
}

func nextTransition(now time.Time, on, off clock) (time.Time, bool) {
	onToday := on.onDate(now)
	offToday := off.onDate(now)
	if !offToday.After(onToday) {
		offToday = offToday.AddDate(0, 0, 1)
	}

	candidates := []struct {
		at time.Time
		on bool
	}{
		{onToday.AddDate(0, 0, -1), true},
		{offToday.AddDate(0, 0, -1), false},
		{onToday, true},
		{offToday, false},
		{onToday.AddDate(0, 0, 1), true},
		{offToday.AddDate(0, 0, 1), false},
	}

	var best time.Time
	var bestOn bool
	found := false
	for _, candidate := range candidates {
		if candidate.at.After(now) && (!found || candidate.at.Before(best)) {
			best, bestOn, found = candidate.at, candidate.on, true
		}
	}
	return best, bestOn
}

type TimerSnapshot struct {
	Enabled     bool       `json:"enabled"`
	On          string     `json:"on"`
	Off         string     `json:"off"`
	Manual      *bool      `json:"manual,omitempty"`
	ManualSince *time.Time `json:"manual_since,omitempty"`
	Desired     *bool      `json:"desired_on,omitempty"`
	Next        *time.Time `json:"next_transition,omitempty"`
	NextOn      bool       `json:"next_is_on"`
	LastEvent   string     `json:"last_event,omitempty"`
	LastEventAt *time.Time `json:"last_event_at,omitempty"`
}

type Timer struct {
	plug Actuator

	mu          sync.RWMutex
	enabled     bool
	on          clock
	off         clock
	manual      *bool
	manualSince time.Time
	lastEvent   string
	lastEventAt time.Time
}

func NewTimer(plug Actuator) *Timer {
	on, _ := parseClock("18:00")
	off, _ := parseClock("23:00")
	return &Timer{plug: plug, on: on, off: off}
}

func (t *Timer) SetWindow(enabled bool, onText, offText string) error {
	on, err := parseClock(onText)
	if err != nil {
		return err
	}
	off, err := parseClock(offText)
	if err != nil {
		return err
	}

	t.mu.Lock()
	t.enabled = enabled
	t.on = on
	t.off = off
	t.mu.Unlock()

	t.setEvent(fmt.Sprintf("schedule saved: %s-%s, enabled=%t", on, off, enabled))
	go t.reconcile(context.Background())
	return nil
}

// SetManual pauses the schedule with a nil value clears the override.
func (t *Timer) SetManual(value *bool) {
	t.mu.Lock()
	if value == nil {
		t.manual = nil
		t.manualSince = time.Time{}
	} else {
		copy := *value
		// Date the override from when the lights were first pinned to this
		// state, so "held off for 7 hours" stays true across a page reload or
		// a second press of the same button.
		if t.manual == nil || *t.manual != copy {
			t.manualSince = time.Now()
		}
		t.manual = &copy
	}
	t.mu.Unlock()

	if value == nil {
		t.setEvent("schedule resumed")
	} else {
		t.setEvent("manual override: " + onOff(*value))
	}
	go t.reconcile(context.Background())
}

func (t *Timer) Run(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	t.reconcile(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.reconcile(ctx)
		}
	}
}

func (t *Timer) reconcile(ctx context.Context) {
	now := time.Now()

	t.mu.RLock()
	enabled, on, off := t.enabled, t.on, t.off
	source := "schedule"
	var desired *bool
	if t.manual != nil {
		value := *t.manual
		desired = &value
		source = "manual"
	} else if enabled {
		value := inWindow(now, on, off)
		desired = &value
	} else {
		// No schedule active: refresh the plug state but leave it alone.
		desired = nil
	}
	t.mu.RUnlock()

	actual, err := t.plug.State(ctx)
	if err != nil {
		t.setEvent("plug state failed: " + err.Error())
		return
	}
	if desired == nil || actual == *desired {
		return
	}

	if err := t.plug.Set(ctx, *desired); err != nil {
		t.setEvent(fmt.Sprintf("%s switch failed: %v", source, err))
		return
	}
	t.setEvent(fmt.Sprintf("%s: lights turned %s", source, onOff(*desired)))
}

func (t *Timer) Snapshot() TimerSnapshot {
	now := time.Now()

	t.mu.RLock()
	snap := TimerSnapshot{
		Enabled:   t.enabled,
		On:        t.on.String(),
		Off:       t.off.String(),
		LastEvent: t.lastEvent,
	}
	if t.manual != nil {
		value := *t.manual
		snap.Manual = &value
		snap.Desired = &value
		if !t.manualSince.IsZero() {
			since := t.manualSince
			snap.ManualSince = &since
		}
	} else if t.enabled {
		value := inWindow(now, t.on, t.off)
		snap.Desired = &value
		next, nextOn := nextTransition(now, t.on, t.off)
		if !next.IsZero() {
			snap.Next = &next
			snap.NextOn = nextOn
		}
	}
	if !t.lastEventAt.IsZero() {
		stamp := t.lastEventAt
		snap.LastEventAt = &stamp
	}
	t.mu.RUnlock()

	return snap
}

func (t *Timer) setEvent(message string) {
	t.mu.Lock()
	t.lastEvent = message
	t.lastEventAt = time.Now()
	t.mu.Unlock()
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
