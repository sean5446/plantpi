package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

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
