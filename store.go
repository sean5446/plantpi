package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go: keeps the Pi build CGO_ENABLED=0
)

const historyRetention = 7 * 24 * time.Hour

// store keeps one row per sampling cycle. Complex readings (spectrum channels,
// per-plant soil probes) are stored as JSON so new channels need no migration.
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
		time.Now().Unix(), snap.TemperatureF, snap.HumidityPct, snap.Lux, snap.WhiteCount,
		string(channels), string(soil), plug.On, snap.Status)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM readings WHERE ts < ?`, time.Now().Add(-historyRetention).Unix())
	return err
}

type point struct {
	Time  time.Time
	Value float64
}

// Series returns one metric over the retained window. Keys: temp, humidity,
// lux, white, light, spectrum:<channel name>, soil:<probe name>.
func (s *store) Series(metric string, since time.Time) ([]point, error) {
	if s == nil {
		return nil, nil
	}
	switch {
	case metric == "temp", metric == "humidity", metric == "lux", metric == "white":
		column := map[string]string{
			"temp": "temp_f", "humidity": "humidity", "lux": "lux", "white": "white",
		}[metric]
		return s.columnSeries(column, since)
	case metric == "light":
		return s.columnSeries("light_on", since)
	case strings.HasPrefix(metric, "spectrum:"):
		name := strings.TrimPrefix(metric, "spectrum:")
		index := -1
		for i, channel := range as7343ChannelNames {
			if channel == name {
				index = i
				break
			}
		}
		if index < 0 {
			return nil, fmt.Errorf("unknown spectrum channel %q", name)
		}
		return s.jsonSeries(since, "channels", func(raw string) (float64, bool) {
			var values []uint16
			if json.Unmarshal([]byte(raw), &values) != nil || index >= len(values) {
				return 0, false
			}
			return float64(values[index]), true
		})
	case strings.HasPrefix(metric, "soil:"):
		name := strings.TrimPrefix(metric, "soil:")
		return s.jsonSeries(since, "soil", func(raw string) (float64, bool) {
			var probes []SoilSnapshot
			if json.Unmarshal([]byte(raw), &probes) != nil {
				return 0, false
			}
			for _, probe := range probes {
				if probe.Name == name {
					return probe.Percent, true
				}
			}
			return 0, false
		})
	}
	return nil, fmt.Errorf("unknown metric %q", metric)
}

func (s *store) columnSeries(column string, since time.Time) ([]point, error) {
	rows, err := s.db.Query(fmt.Sprintf(
		"SELECT ts, %s FROM readings WHERE ts >= ? ORDER BY ts", column), since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var points []point
	for rows.Next() {
		var ts int64
		var value float64
		if err := rows.Scan(&ts, &value); err != nil {
			return nil, err
		}
		points = append(points, point{time.Unix(ts, 0), value})
	}
	return points, rows.Err()
}

func (s *store) jsonSeries(since time.Time, column string, extract func(string) (float64, bool)) ([]point, error) {
	rows, err := s.db.Query(fmt.Sprintf(
		"SELECT ts, %s FROM readings WHERE ts >= ? ORDER BY ts", column), since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var points []point
	for rows.Next() {
		var ts int64
		var raw string
		if err := rows.Scan(&ts, &raw); err != nil {
			return nil, err
		}
		if value, ok := extract(raw); ok {
			points = append(points, point{time.Unix(ts, 0), value})
		}
	}
	return points, rows.Err()
}
