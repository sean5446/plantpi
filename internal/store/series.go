package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"plantpi/internal/sensors"
)

type Point struct {
	Time  time.Time
	Value float64
}

// Series returns one metric over the retained window. Fresh data comes from
// the raw table; anything older than a day comes from the hourly rollup.
// Keys: temp, humidity, lux, white, light, spectrum:<channel>, soil:#<input>
// and the legacy soil:<probe name>.
func (s *Store) Series(metric string, since time.Time) ([]Point, error) {
	series, err := s.SeriesBatch([]string{metric}, since)
	if err != nil {
		return nil, err
	}
	return series[metric], nil
}

// SeriesBatch returns several metrics at once. JSON columns such as channels
// and soil are parsed once per row, so the spectrum view does not re-read and
// re-parse the same readings for every wavelength.
func (s *Store) SeriesBatch(metrics []string, since time.Time) (map[string][]Point, error) {
	if s == nil {
		return map[string][]Point{}, nil
	}
	specs, err := metricSpecs(metrics)
	if err != nil {
		return nil, err
	}
	series := make(map[string][]Point, len(specs))
	for _, spec := range specs {
		series[spec.metric] = nil
	}

	cutoff := time.Now().Add(-RawRetention)
	rawSince := since
	if rawSince.Before(cutoff) {
		rawSince = cutoff
	}
	if since.Before(cutoff) {
		if err := s.scanSeries("hourly", specs, since, cutoff, series); err != nil {
			return nil, err
		}
	}
	if err := s.scanSeries("readings", specs, rawSince, time.Time{}, series); err != nil {
		return nil, err
	}
	return series, nil
}

type metricKind int

const (
	metricColumn metricKind = iota
	metricSpectrum
	metricSoil
	// metricDerived is computed from other columns at read time rather than
	// stored. VPD is a pure function of temperature and humidity, so keeping
	// a column for it would only create a third value that can disagree with
	// the two it comes from.
	metricDerived
)

type metricSpec struct {
	metric    string
	kind      metricKind
	column    string
	index     int
	probe     string
	byChannel bool
}

func metricSpecs(metrics []string) ([]metricSpec, error) {
	seen := make(map[string]bool, len(metrics))
	specs := make([]metricSpec, 0, len(metrics))
	for _, metric := range metrics {
		if seen[metric] {
			continue
		}
		seen[metric] = true
		spec, err := metricSpecFor(metric)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func metricSpecFor(metric string) (metricSpec, error) {
	switch metric {
	case "temp":
		return metricSpec{metric: metric, kind: metricColumn, column: "temp_f"}, nil
	case "humidity":
		return metricSpec{metric: metric, kind: metricColumn, column: "humidity"}, nil
	case "lux":
		return metricSpec{metric: metric, kind: metricColumn, column: "lux"}, nil
	case "white":
		return metricSpec{metric: metric, kind: metricColumn, column: "white"}, nil
	case "light":
		return metricSpec{metric: metric, kind: metricColumn, column: "light_on"}, nil
	case "vpd":
		return metricSpec{metric: metric, kind: metricDerived, column: "vpd"}, nil
	}
	if name, ok := strings.CutPrefix(metric, "spectrum:"); ok {
		for i, channel := range sensors.AS7343ChannelNames {
			if channel == name {
				return metricSpec{metric: metric, kind: metricSpectrum, column: "channels", index: i}, nil
			}
		}
		return metricSpec{}, fmt.Errorf("unknown spectrum channel %q", name)
	}
	if name, ok := strings.CutPrefix(metric, "soil:"); ok {
		// "#0".."#3" address the ADS1115 input, so renaming a probe keeps its
		// history. A bare name still works for links saved before that change.
		if digits, isChannel := strings.CutPrefix(name, "#"); isChannel {
			channel, err := strconv.Atoi(digits)
			if err != nil || channel < 0 {
				return metricSpec{}, fmt.Errorf("bad soil input %q", name)
			}
			return metricSpec{metric: metric, kind: metricSoil, column: "soil", index: channel, byChannel: true}, nil
		}
		return metricSpec{metric: metric, kind: metricSoil, column: "soil", probe: name}, nil
	}
	return metricSpec{}, fmt.Errorf("unknown metric %q", metric)
}

func (s *Store) scanSeries(table string, specs []metricSpec, since, until time.Time, series map[string][]Point) error {
	needChannels, needSoil := false, false
	for _, spec := range specs {
		switch spec.kind {
		case metricSpectrum:
			needChannels = true
		case metricSoil:
			needSoil = true
		}
	}

	columns := []string{"ts", "temp_f", "humidity", "lux", "white", "light_on"}
	if needChannels {
		columns = append(columns, "channels")
	}
	if needSoil {
		columns = append(columns, "soil")
	}
	query := fmt.Sprintf("SELECT %s FROM %s WHERE ts >= ?", strings.Join(columns, ", "), table)
	args := []any{since.Unix()}
	if !until.IsZero() {
		query += " AND ts < ?"
		args = append(args, until.Unix())
	}
	query += " ORDER BY ts"

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var ts int64
		var temp, humidity, lux, white, light sql.NullFloat64
		var channelsRaw, soilRaw sql.NullString
		dest := []any{&ts, &temp, &humidity, &lux, &white, &light}
		if needChannels {
			dest = append(dest, &channelsRaw)
		}
		if needSoil {
			dest = append(dest, &soilRaw)
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}

		when := time.Unix(ts, 0)
		var channels []float64
		var channelsParsed bool
		var probes []Soil
		var soilParsed bool

		for _, spec := range specs {
			switch spec.kind {
			case metricColumn:
				var value sql.NullFloat64
				switch spec.column {
				case "temp_f":
					value = temp
				case "humidity":
					value = humidity
				case "lux":
					value = lux
				case "white":
					value = white
				case "light_on":
					value = light
				}
				if value.Valid {
					series[spec.metric] = append(series[spec.metric], Point{Time: when, Value: value.Float64})
				}
			case metricDerived:
				// Both halves must be present: an hour that averaged a
				// temperature but no humidity cannot yield a deficit.
				if spec.column == "vpd" && temp.Valid && humidity.Valid {
					deficit := sensors.VapourPressureDeficitKPa(temp.Float64, humidity.Float64)
					series[spec.metric] = append(series[spec.metric], Point{Time: when, Value: deficit})
				}
			case metricSpectrum:
				if !channelsParsed {
					if channelsRaw.Valid && channelsRaw.String != "" {
						_ = json.Unmarshal([]byte(channelsRaw.String), &channels)
					}
					channelsParsed = true
				}
				if spec.index < len(channels) {
					series[spec.metric] = append(series[spec.metric], Point{Time: when, Value: channels[spec.index]})
				}
			case metricSoil:
				if !soilParsed {
					if soilRaw.Valid && soilRaw.String != "" {
						_ = json.Unmarshal([]byte(soilRaw.String), &probes)
					}
					soilParsed = true
				}
				for _, probe := range probes {
					if (spec.byChannel && probe.Channel == spec.index) || (!spec.byChannel && probe.Name == spec.probe) {
						series[spec.metric] = append(series[spec.metric], Point{Time: when, Value: probe.Percent})
						break
					}
				}
			}
		}
	}
	return rows.Err()
}
