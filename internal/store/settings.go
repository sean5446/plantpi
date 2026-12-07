package store

import (
	"database/sql"
	"errors"
)

// SaveSettings stores the app's already-encoded settings blob. Keeping the
// schema in the app means this package needs to know nothing about Settings.
func (s *Store) SaveSettings(raw []byte) error {
	if s == nil {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO settings (id, value) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET value=excluded.value`, string(raw))
	return err
}

// LoadSettings returns the stored blob and whether one exists. A missing row
// is not an error; the caller supplies defaults.
func (s *Store) LoadSettings() ([]byte, bool, error) {
	if s == nil {
		return nil, false, nil
	}
	var raw string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE id = 1`).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return []byte(raw), true, nil
}
