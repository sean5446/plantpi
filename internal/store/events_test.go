package store

import (
	"strings"
	"testing"
	"time"
)

func TestEventsRoundTripInOrder(t *testing.T) {
	s := openTestStore(t)
	base := time.Now().Truncate(time.Second)

	// Saved out of order on purpose: the chart needs them by time, not by
	// the order someone happened to type them in.
	for _, c := range []struct {
		offset time.Duration
		note   string
	}{
		{-2 * time.Hour, "Repotted"},
		{-6 * time.Hour, "Watered"},
		{-time.Hour, "Fed"},
	} {
		if _, err := s.SaveEvent(base.Add(c.offset), c.note); err != nil {
			t.Fatal(err)
		}
	}

	events, err := s.Events(base.Add(-24*time.Hour), base)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Watered", "Repotted", "Fed"}
	if len(events) != len(want) {
		t.Fatalf("got %d events, want %d", len(events), len(want))
	}
	for i, note := range want {
		if events[i].Note != note {
			t.Errorf("event %d = %q, want %q", i, events[i].Note, note)
		}
		if events[i].ID == 0 {
			t.Errorf("event %d has no id, so it could never be deleted", i)
		}
	}
}

func TestEventsWindowExcludesWhatFallsOutside(t *testing.T) {
	s := openTestStore(t)
	now := time.Now().Truncate(time.Second)
	for _, c := range []struct {
		at   time.Time
		note string
	}{
		{now.Add(-40 * time.Hour), "too old"},
		{now.Add(-2 * time.Hour), "inside"},
	} {
		if _, err := s.SaveEvent(c.at, c.note); err != nil {
			t.Fatal(err)
		}
	}

	events, err := s.Events(now.Add(-24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Note != "inside" {
		t.Errorf("got %+v, want only the event inside the window", events)
	}
}

func TestSaveEventRejectsAnEmptyNote(t *testing.T) {
	s := openTestStore(t)
	for _, note := range []string{"", "   ", "\t\n"} {
		if _, err := s.SaveEvent(time.Now(), note); err != ErrEmptyNote {
			t.Errorf("note %q returned %v, want ErrEmptyNote", note, err)
		}
	}
}

// A note is a chart label, so it is trimmed to fit rather than rejected --
// and trimmed by runes, so a long note in any script cannot be cut mid
// character.
func TestSaveEventTrimsALongNote(t *testing.T) {
	s := openTestStore(t)
	event, err := s.SaveEvent(time.Now(), strings.Repeat("é", EventNoteLimit+50))
	if err != nil {
		t.Fatal(err)
	}
	if got := len([]rune(event.Note)); got != EventNoteLimit {
		t.Errorf("note kept %d runes, want %d", got, EventNoteLimit)
	}
	if !strings.HasPrefix(event.Note, "é") {
		t.Error("note was cut mid-character")
	}
}

func TestDeleteEventRemovesOnlyThatOne(t *testing.T) {
	s := openTestStore(t)
	now := time.Now()
	keep, err := s.SaveEvent(now.Add(-time.Hour), "keep me")
	if err != nil {
		t.Fatal(err)
	}
	drop, err := s.SaveEvent(now.Add(-2*time.Hour), "a typo")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteEvent(drop.ID); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(now.Add(-24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].ID != keep.ID {
		t.Errorf("got %+v, want only the kept event", events)
	}
}

// Readings are pruned after a day; the note explaining a jump must outlive
// them, or the history keeps the step change and loses the reason for it.
func TestPruneLeavesEventsAlone(t *testing.T) {
	s := openTestStore(t)
	now := time.Now()
	if _, err := s.SaveEvent(now.Add(-300*24*time.Hour), "repotted last year"); err != nil {
		t.Fatal(err)
	}
	if err := s.prune(now); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(now.Add(-365*24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Errorf("got %d events after a prune, want the old one kept", len(events))
	}
}
