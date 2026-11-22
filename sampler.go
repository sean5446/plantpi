package main

import "time"

// SampleResult is one cycle of readings from any source. A source only reports
// values and failures; the Sensor owns timestamps, locking and status rules.
type SampleResult struct {
	TemperatureC float64
	HumidityPct  float64
	DHTOK        bool
	DHTError     string

	Lux        float64
	WhiteCount uint16
	VEMLOK     bool
	VEMLError  string

	Channels []uint16
	ASOK     bool
	ASError  string

	Soil []SoilReading
}

// SoilReading is one probe's contribution to a SampleResult.
type SoilReading struct {
	Raw     int16
	Voltage float64
	Percent float64
	OK      bool
	Error   string

	// LastGood overrides the recorded good time (used to simulate stale data).
	// ResetGood clears it (used to simulate a disconnected probe).
	LastGood  *time.Time
	ResetGood bool
}

// Sampler is implemented by the hardware reader and the demo generator. Adding
// a new kind of source means implementing this interface, not cloning the
// background loop or the snapshot bookkeeping.
type Sampler interface {
	Sample(now time.Time) SampleResult
	Close() error
}

// applySample folds one result into the cached snapshot. Failed readings keep
// their last good values and timestamps, so a single failure becomes a warning
// rather than erasing the reading.
func applySample(snap *SensorSnapshot, result SampleResult, now time.Time) {
	if result.DHTOK {
		snap.TemperatureC = result.TemperatureC
		snap.HumidityPct = result.HumidityPct
		snap.dhtLastGood = &now
	}
	snap.DHTOK = result.DHTOK
	snap.DHTError = result.DHTError

	if result.VEMLOK {
		snap.Lux = result.Lux
		snap.WhiteCount = result.WhiteCount
		snap.vemlLastGood = &now
	}
	snap.VEMLOK = result.VEMLOK
	snap.VEMLError = result.VEMLError

	if result.ASOK {
		snap.Channels = append([]uint16(nil), result.Channels...)
		snap.asLastGood = &now
	}
	snap.ASOK = result.ASOK
	snap.ASError = result.ASError

	for i := range snap.Soil {
		if i >= len(result.Soil) {
			break
		}
		reading := result.Soil[i]
		target := &snap.Soil[i]
		target.Raw = reading.Raw
		target.Voltage = reading.Voltage
		target.Percent = reading.Percent
		target.OK = reading.OK
		target.Error = reading.Error
		switch {
		case reading.OK:
			target.LastGood = &now
		case reading.ResetGood:
			target.LastGood = nil
		case reading.LastGood != nil:
			target.LastGood = reading.LastGood
		}
	}

	finalizeSensorSnapshot(snap)
	if snap.OK {
		snap.UpdatedAt = &now
	}
}
