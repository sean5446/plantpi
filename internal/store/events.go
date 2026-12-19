package store

import (
	"errors"
	"strings"
	"time"
)

// Event is something you did to the plant: repotted it, fed it, moved it to
// a brighter corner. The sensors record what happened; an event records why,
// which is the part no probe can supply and the part you will have forgotten
// by the time a chart makes you ask.
type Event struct {
	ID   int64     `json:"id"`
	Time time.Time `json:"time"`
	Note string    `json:"note"`
}

// EventNoteLimit keeps a note to a line that fits a chart label. It is a
// marker on a graph, not a journal entry.
const EventNoteLimit = 120

var ErrEmptyNote = errors.New("an event needs a note")

// SaveEvent records one event and returns it with its assigned id.
func (s *Store) SaveEvent(when time.Time, note string) (Event, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return Event{}, ErrEmptyNote
	}
	if len([]rune(note)) > EventNoteLimit {
		note = string([]rune(note)[:EventNoteLimit])
	}
	result, err := s.db.Exec(`INSERT INTO events (ts, note) VALUES (?, ?)`, when.Unix(), note)
	if err != nil {
		return Event{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Event{}, err
	}
	return Event{ID: id, Time: when, Note: note}, nil
}

// Events returns everything recorded in a window, oldest first.
//
// Unlike readings, events are never pruned. A year of them is a few kilobytes
// against a database already holding hourly rows for the same year, and the
// note explaining a step change in a chart is worth more than the readings
// around it once those readings are a year old.
func (s *Store) Events(since, until time.Time) ([]Event, error) {
	rows, err := s.db.Query(
		`SELECT id, ts, note FROM events WHERE ts >= ? AND ts <= ? ORDER BY ts`,
		since.Unix(), until.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []Event
	for rows.Next() {
		var event Event
		var ts int64
		if err := rows.Scan(&event.ID, &ts, &event.Note); err != nil {
			return nil, err
		}
		event.Time = time.Unix(ts, 0)
		events = append(events, event)
	}
	return events, rows.Err()
}

// DeleteEvent removes one event. Typos on a chart that keeps a year of
// history are worth being able to take back.
func (s *Store) DeleteEvent(id int64) error {
	_, err := s.db.Exec(`DELETE FROM events WHERE id = ?`, id)
	return err
}
