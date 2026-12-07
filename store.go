package main

import (
	"database/sql"
	"encoding/json"
	"time"

	_ "modernc.org/sqlite" // pure Go: keeps the Pi build CGO_ENABLED=0
)

const (
	rawRetention    = 24 * time.Hour
	rollupRetention = 365 * 24 * time.Hour
	hourSeconds     = int64(3600)
)

// store keeps detailed readings for a day and hourly averages for a year.
// Complex readings (spectrum channels, per-plant probes) are JSON so new
// channels need no migration.
type store struct {
	db *sql.DB
}

func openStore(path string) (*store, error) {
	if path == "" {
		return nil, nil
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite writes are serialized
	_, err = db.Exec(`
		PRAGMA busy_timeout=5000;
		CREATE TABLE IF NOT EXISTS readings (
			ts INTEGER PRIMARY KEY,
			temp_f REAL, humidity REAL, lux REAL, white INTEGER,
			channels TEXT NOT NULL DEFAULT '[]',
			soil TEXT NOT NULL DEFAULT '[]',
			light_on INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE IF NOT EXISTS hourly (
			ts INTEGER PRIMARY KEY,
			temp_f REAL, humidity REAL, lux REAL, white REAL,
			channels TEXT NOT NULL DEFAULT '[]',
			soil TEXT NOT NULL DEFAULT '[]',
			light_on REAL NOT NULL DEFAULT 0,
			samples INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			value TEXT NOT NULL
		);`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &store{db: db}, nil
}

func (s *store) Close() error {
	if s == nil {
		return nil
	}
	return s.db.Close()
}

func (s *store) Save(snap SensorSnapshot, plug PlugSnapshot) error {
	return s.saveAt(time.Now(), snap, plug)
}

// saveAt is also used by tests to build a history with known timestamps.
func (s *store) saveAt(now time.Time, snap SensorSnapshot, plug PlugSnapshot) error {
	if s == nil {
		return nil
	}
	if err := s.insertReading(now, snap, plug); err != nil {
		return err
	}
	if err := s.rollupHour(now.Unix() - now.Unix()%hourSeconds); err != nil {
		return err
	}
	return s.prune(now)
}

func (s *store) insertReading(now time.Time, snap SensorSnapshot, plug PlugSnapshot) error {
	if s == nil {
		return nil
	}
	channels, _ := json.Marshal(snap.Channels)
	soil, _ := json.Marshal(snap.Soil)
	_, err := s.db.Exec(`INSERT INTO readings
		(ts, temp_f, humidity, lux, white, channels, soil, light_on, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(ts) DO UPDATE SET temp_f=excluded.temp_f, humidity=excluded.humidity,
		lux=excluded.lux, white=excluded.white, channels=excluded.channels,
		soil=excluded.soil, light_on=excluded.light_on, status=excluded.status`,
		now.Unix(), snap.TemperatureF, snap.HumidityPct, snap.Lux, snap.WhiteCount,
		string(channels), string(soil), plug.On, snap.Status)
	return err
}

func (s *store) prune(now time.Time) error {
	if s == nil {
		return nil
	}
	if _, err := s.db.Exec(`DELETE FROM readings WHERE ts < ?`, now.Add(-rawRetention).Unix()); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM hourly WHERE ts < ?`, now.Add(-rollupRetention).Unix())
	return err
}
