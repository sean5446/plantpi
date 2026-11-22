package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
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

// rollupHour recomputes the average of the current hour from raw rows. With a
// one-minute history interval that is at most 60 small rows, so there is no
// need for incremental counters or fragile JSON SQL.
func (s *store) rollupHour(bucket int64) error {
	if s == nil {
		return nil
	}
	rows, err := s.db.Query(`SELECT temp_f, humidity, lux, white, channels, soil, light_on
		FROM readings WHERE ts >= ? AND ts < ?`, bucket, bucket+hourSeconds)
	if err != nil {
		return err
	}
	defer rows.Close()

	var (
		n                                           int
		tempSum, humSum, luxSum, whiteSum, lightSum float64
		channelSums                                 = make([]float64, len(as7343ChannelNames))
		channelN                                    int
		soilSums                                    = map[string]float64{}
		soilN                                       = map[string]int{}
	)
	for rows.Next() {
		var temp, hum, lux, white, light sql.NullFloat64
		var channelsRaw, soilRaw string
		if err := rows.Scan(&temp, &hum, &lux, &white, &channelsRaw, &soilRaw, &light); err != nil {
			return err
		}
		n++
		if temp.Valid {
			tempSum += temp.Float64
		}
		if hum.Valid {
			humSum += hum.Float64
		}
		if lux.Valid {
			luxSum += lux.Float64
		}
		if white.Valid {
			whiteSum += white.Float64
		}
		if light.Valid {
			lightSum += light.Float64
		}
		var channels []float64
		if json.Unmarshal([]byte(channelsRaw), &channels) == nil && len(channels) > 0 {
			channelN++
			for i, value := range channels {
				if i < len(channelSums) {
					channelSums[i] += value
				}
			}
		}
		var probes []SoilSnapshot
		if json.Unmarshal([]byte(soilRaw), &probes) == nil {
			for _, probe := range probes {
				soilSums[probe.Name] += probe.Percent
				soilN[probe.Name]++
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}

	avgChannels := make([]uint16, len(channelSums))
	if channelN > 0 {
		for i, sum := range channelSums {
			avgChannels[i] = uint16(sum / float64(channelN))
		}
	}
	avgSoil := make([]SoilSnapshot, 0, len(soilSums))
	for name, sum := range soilSums {
		avgSoil = append(avgSoil, SoilSnapshot{Name: name, Percent: sum / float64(soilN[name])})
	}
	channelsJSON, _ := json.Marshal(avgChannels)
	soilJSON, _ := json.Marshal(avgSoil)

	_, err = s.db.Exec(`INSERT INTO hourly
		(ts, temp_f, humidity, lux, white, channels, soil, light_on, samples)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(ts) DO UPDATE SET temp_f=excluded.temp_f, humidity=excluded.humidity,
		lux=excluded.lux, white=excluded.white, channels=excluded.channels,
		soil=excluded.soil, light_on=excluded.light_on, samples=excluded.samples`,
		bucket, tempSum/float64(n), humSum/float64(n), luxSum/float64(n),
		whiteSum/float64(n), string(channelsJSON), string(soilJSON),
		lightSum/float64(n), n)
	return err
}

func (s *store) SaveSettings(st Settings) error {
	if s == nil {
		return nil
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings (id, value) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET value=excluded.value`, string(raw))
	return err
}

func (s *store) LoadSettings(defaults Settings) Settings {
	if s == nil {
		return defaults
	}
	var raw string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE id = 1`).Scan(&raw); err != nil {
		return defaults
	}
	var st Settings
	if json.Unmarshal([]byte(raw), &st) != nil {
		return defaults
	}
	// Fill in fields from older databases rather than failing at startup.
	if st.On == "" {
		st.On = defaults.On
	}
	if st.Off == "" {
		st.Off = defaults.Off
	}
	for _, field := range []struct {
		value    *int
		fallback int
	}{
		{&st.DHT, defaults.DHT}, {&st.Light, defaults.Light},
		{&st.Spectrum, defaults.Spectrum}, {&st.Soil, defaults.Soil},
		{&st.History, defaults.History},
	} {
		if *field.value == 0 {
			*field.value = field.fallback
		}
	}
	return st
}

type point struct {
	Time  time.Time
	Value float64
}

// Series returns one metric over the retained window. Fresh data comes from
// the raw table; anything older than a day comes from the hourly rollup.
// Keys: temp, humidity, lux, white, light, spectrum:<channel>, soil:<probe>.
func (s *store) Series(metric string, since time.Time) ([]point, error) {
	if s == nil {
		return nil, nil
	}
	cutoff := time.Now().Add(-rawRetention)
	rawSince := since
	if rawSince.Before(cutoff) {
		rawSince = cutoff
	}
	points, err := s.seriesIn("readings", metric, rawSince, time.Time{})
	if err != nil {
		return nil, err
	}
	if since.Before(cutoff) {
		older, err := s.seriesIn("hourly", metric, since, cutoff)
		if err != nil {
			return nil, err
		}
		points = append(older, points...)
	}
	return points, nil
}

func (s *store) seriesIn(table, metric string, since, until time.Time) ([]point, error) {
	var column string
	var extract func(string) (float64, bool)
	switch {
	case metric == "temp", metric == "humidity", metric == "lux", metric == "white":
		column = map[string]string{
			"temp": "temp_f", "humidity": "humidity", "lux": "lux", "white": "white",
		}[metric]
	case metric == "light":
		column = "light_on"
	case strings.HasPrefix(metric, "spectrum:"):
		extract = spectrumExtractor(strings.TrimPrefix(metric, "spectrum:"))
		if extract == nil {
			return nil, fmt.Errorf("unknown spectrum channel %q", strings.TrimPrefix(metric, "spectrum:"))
		}
		column = "channels"
	case strings.HasPrefix(metric, "soil:"):
		column = "soil"
		extract = soilExtractor(strings.TrimPrefix(metric, "soil:"))
	default:
		return nil, fmt.Errorf("unknown metric %q", metric)
	}

	query := fmt.Sprintf("SELECT ts, %s FROM %s WHERE ts >= ?", column, table)
	args := []any{since.Unix()}
	if !until.IsZero() {
		query += " AND ts < ?"
		args = append(args, until.Unix())
	}
	query += " ORDER BY ts"
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var points []point
	for rows.Next() {
		var ts int64
		if extract != nil {
			var raw sql.NullString
			if err := rows.Scan(&ts, &raw); err != nil {
				return nil, err
			}
			if raw.Valid {
				if value, ok := extract(raw.String); ok {
					points = append(points, point{time.Unix(ts, 0), value})
				}
			}
			continue
		}
		var value sql.NullFloat64
		if err := rows.Scan(&ts, &value); err != nil {
			return nil, err
		}
		if value.Valid {
			points = append(points, point{time.Unix(ts, 0), value.Float64})
		}
	}
	return points, rows.Err()
}

func spectrumExtractor(name string) func(string) (float64, bool) {
	index := -1
	for i, channel := range as7343ChannelNames {
		if channel == name {
			index = i
			break
		}
	}
	if index < 0 {
		return nil
	}
	return func(raw string) (float64, bool) {
		var values []float64
		if json.Unmarshal([]byte(raw), &values) != nil || index >= len(values) {
			return 0, false
		}
		return values[index], true
	}
}

func soilExtractor(name string) func(string) (float64, bool) {
	return func(raw string) (float64, bool) {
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
	}
}
