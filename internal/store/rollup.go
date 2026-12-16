package store

import (
	"database/sql"
	"encoding/json"

	"plantpi/internal/sensors"
)

// rollupHour recomputes the average of the current hour from raw rows. With a
// one-minute history interval that is at most 60 small rows, so there is no
// need for incremental counters or fragile JSON SQL.
func (s *Store) rollupHour(bucket int64) error {
	if s == nil {
		return nil
	}
	rows, err := s.db.Query(`SELECT temp_f, humidity, lux, white, channels, soil, light_on
		FROM readings WHERE ts >= ? AND ts < ?`, bucket, bucket+hourSeconds)
	if err != nil {
		return err
	}
	defer rows.Close()

	// Each column carries its own count. Dividing every sum by the row count
	// would let one missing temperature pull the hour's average toward zero,
	// which is the same mistake as storing the gap as a zero in the first place.
	var (
		n                                           int
		tempN, humN, luxN, whiteN, lightN           int
		tempSum, humSum, luxSum, whiteSum, lightSum float64
		channelSums                                 = make([]float64, len(sensors.AS7343ChannelNames))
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
			tempN++
		}
		if hum.Valid {
			humSum += hum.Float64
			humN++
		}
		if lux.Valid {
			luxSum += lux.Float64
			luxN++
		}
		if white.Valid {
			whiteSum += white.Float64
			whiteN++
		}
		if light.Valid {
			lightSum += light.Float64
			lightN++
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
		var probes []Soil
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
	avgSoil := make([]Soil, 0, len(soilSums))
	for name, sum := range soilSums {
		avgSoil = append(avgSoil, Soil{Name: name, Percent: sum / float64(soilN[name])})
	}
	// nil, not zero, when an hour holds no reading for that column.
	avg := func(sum float64, count int) any {
		if count == 0 {
			return nil
		}
		return sum / float64(count)
	}
	channelsJSON, _ := json.Marshal(avgChannels)
	soilJSON, _ := json.Marshal(avgSoil)

	_, err = s.db.Exec(`INSERT INTO hourly
		(ts, temp_f, humidity, lux, white, channels, soil, light_on, samples)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(ts) DO UPDATE SET temp_f=excluded.temp_f, humidity=excluded.humidity,
		lux=excluded.lux, white=excluded.white, channels=excluded.channels,
		soil=excluded.soil, light_on=excluded.light_on, samples=excluded.samples`,
		bucket, avg(tempSum, tempN), avg(humSum, humN), avg(luxSum, luxN),
		avg(whiteSum, whiteN), string(channelsJSON), string(soilJSON),
		avg(lightSum, lightN), n)
	return err
}
