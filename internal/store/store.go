package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go: keeps the Pi build CGO_ENABLED=0
)

const (
	RawRetention    = 24 * time.Hour
	RollupRetention = 365 * 24 * time.Hour
	hourSeconds     = int64(3600)
)

// Soil is one probe reading as persisted. The JSON shape matches the
// dashboard's SoilSnapshot so existing databases keep working.
type Soil struct {
	Name     string     `json:"name"`
	Channel  int        `json:"channel"`
	Raw      int16      `json:"raw"`
	Voltage  float64    `json:"voltage"`
	Percent  float64    `json:"pct"`
	OK       bool       `json:"ok"`
	Error    string     `json:"error,omitempty"`
	Status   string     `json:"status"`
	LastGood *time.Time `json:"last_good,omitempty"`
	DryV     float64    `json:"dry_v"`
	WetV     float64    `json:"wet_v"`
}

// Reading is one sample to persist. It is deliberately owned by this package
// so persistence does not depend on the dashboard's snapshot types.
// A nil measurement means "no reading", which is not the same as zero: a
// sensor that has never answered used to be stored as 0, and 0 degrees is a
// plausible-looking temperature that quietly became the minimum of the day.
// The columns are already nullable and the read path skips invalid values.
type Reading struct {
	Time         time.Time
	TemperatureF *float64
	HumidityPct  *float64
	Lux          *float64
	WhiteCount   *uint16
	Channels     []uint16
	Soil         []Soil
	LightOn      bool
	Status       string
}

// Store keeps detailed readings for a day and hourly averages for a year.
// Complex readings (spectrum channels, per-plant probes) are JSON so new
// channels need no migration.
type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, nil
	}
	// The pragmas go in the DSN so the driver applies them to every
	// connection it opens. journal_mode is a property of the file and
	// persists, but synchronous is per-connection: set once over an open
	// handle it silently reverts to FULL the moment database/sql replaces
	// that connection, and nothing anywhere would say so.
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite writes are serialized

	// The database lives on an SD card that a history row is written to
	// every minute, and flash wears out by erase cycle rather than by byte.
	//
	// SQLite's default rollback journal is close to the worst case for
	// that. Every single commit creates a -journal file, writes the
	// original pages into it, fsyncs, writes the new pages, fsyncs again,
	// then deletes the journal -- and ext4 journals each of those metadata
	// operations in turn. Measured on the Pi, that cost about 500 MB of
	// card writes a day to store a few hundred kilobytes of readings.
	//
	// WAL appends commits to one file that is reused, and NORMAL fsyncs at
	// a checkpoint rather than on every commit. The trade is that a power
	// cut can lose the last few transactions -- which here is the last
	// minute of sensor readings, against a database that is never
	// corrupted either way. That is an easy trade for a houseplant.
	_, err = db.Exec(`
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
		);
		CREATE TABLE IF NOT EXISTS events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			note TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS events_ts ON events (ts);`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) Save(r Reading) error {
	if s == nil {
		return nil
	}
	if r.Time.IsZero() {
		r.Time = time.Now()
	}
	if err := s.insertReading(r); err != nil {
		return err
	}
	if err := s.rollupHour(r.Time.Unix() - r.Time.Unix()%hourSeconds); err != nil {
		return err
	}
	return s.prune(r.Time)
}

func (s *Store) insertReading(r Reading) error {
	if s == nil {
		return nil
	}
	channels, _ := json.Marshal(r.Channels)
	soil, _ := json.Marshal(r.Soil)
	_, err := s.db.Exec(`INSERT INTO readings
		(ts, temp_f, humidity, lux, white, channels, soil, light_on, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(ts) DO UPDATE SET temp_f=excluded.temp_f, humidity=excluded.humidity,
		lux=excluded.lux, white=excluded.white, channels=excluded.channels,
		soil=excluded.soil, light_on=excluded.light_on, status=excluded.status`,
		r.Time.Unix(), r.TemperatureF, r.HumidityPct, r.Lux, r.WhiteCount,
		string(channels), string(soil), r.LightOn, r.Status)
	return err
}

func (s *Store) prune(now time.Time) error {
	if s == nil {
		return nil
	}
	if _, err := s.db.Exec(`DELETE FROM readings WHERE ts < ?`, now.Add(-RawRetention).Unix()); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM hourly WHERE ts < ?`, now.Add(-RollupRetention).Unix())
	return err
}

// dsn builds the connection string. An in-memory or already-decorated path
// is left alone; anything else gets the write settings that keep the SD
// card alive, applied per connection.
func dsn(path string) string {
	if strings.Contains(path, "?") || strings.HasPrefix(path, ":memory:") {
		return path
	}
	return path + "?" + strings.Join([]string{
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=busy_timeout(5000)",
	}, "&")
}
