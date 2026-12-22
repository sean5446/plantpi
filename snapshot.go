package main

import (
	"time"

	"plantpi/internal/sensors"
)

// SoilSnapshot is one calibrated capacitive probe.
type SoilSnapshot struct {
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
	// Pegged marks a reading that fell outside the calibrated dry..wet span
	// and was clamped to 0 or 100 %. Without it a mis-calibrated probe looks
	// like a perfectly healthy 100 %.
	Pegged bool `json:"pegged,omitempty"`
}

// SensorSnapshot is a point-in-time copy of all sensor readings. Page requests
// and /status only read this, never the hardware.
type SensorSnapshot struct {
	TemperatureF float64 `json:"temperature_f"`
	HumidityPct  float64 `json:"humidity_pct"`
	// Named for the role, not the part. These were dht11_* when a DHT was
	// the only air sensor plantpi could read; the fitted sensor may now be
	// an AM2302 or an I2C SHT4x, and a status field that names the wrong
	// chip is how a miswired sensor stays unnoticed.
	// VPDkPa is derived from the two readings above, not measured, so it is
	// only meaningful when the air sensor is.
	VPDkPa float64 `json:"vpd_kpa,omitempty"`

	DHTOK     bool   `json:"air_ok"`
	DHTError  string `json:"air_error,omitempty"`
	DHTStatus string `json:"air_status"`
	// DHTLastGood is when the air sensor last answered. The AM2302 misses a
	// few percent of reads -- the protocol encodes bits as 26 vs 70 µs
	// pulses, and any scheduling hiccup on a non-realtime kernel corrupts
	// the frame -- so a single failure is normal and the reading beside it
	// is still worth showing. Exported so the page can say how old it is.
	DHTLastGood *time.Time `json:"air_last_good,omitempty"`

	Lux        float64 `json:"lux,omitempty"`
	WhiteCount uint16  `json:"veml7700_white_count,omitempty"`
	VEMLOK     bool    `json:"veml7700_ok"`
	VEMLError  string  `json:"veml7700_error,omitempty"`
	VEMLStatus string  `json:"veml7700_status"`

	Channels []uint16 `json:"as7343_channels,omitempty"`
	ASOK     bool     `json:"as7343_ok"`
	ASError  string   `json:"as7343_error,omitempty"`
	ASStatus string   `json:"as7343_status"`

	Soil []SoilSnapshot `json:"soil_sensors"`

	// Flat alias for probe 0, kept for anything already reading /status.
	MoisturePct     float64 `json:"soil_moisture_pct,omitempty"`
	MoistureVoltage float64 `json:"soil_moisture_v,omitempty"`
	MoistureRaw     int16   `json:"soil_moisture_raw,omitempty"`
	MoistureOK      bool    `json:"soil_moisture_ok"`
	MoistureError   string  `json:"soil_moisture_error,omitempty"`

	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
	AgeSeconds *int       `json:"age_seconds,omitempty"`
	OK         bool       `json:"ok"`
	Status     string     `json:"status"`

	// startedAt is when sampling began. It separates "has not been read yet"
	// from "is not responding" for the first couple of minutes after a restart.
	startedAt time.Time `json:"-"`

	dhtLastGood  *time.Time `json:"-"`
	vemlLastGood *time.Time `json:"-"`
	asLastGood   *time.Time `json:"-"`
}

func initialSensorSnapshot(soil []SoilConfig) SensorSnapshot {
	snap := SensorSnapshot{
		startedAt:     time.Now(),
		DHTError:      "waiting for first reading",
		VEMLError:     "waiting for first reading",
		ASError:       "waiting for first reading",
		MoistureError: "waiting for first reading",
	}
	for _, config := range soil {
		snap.Soil = append(snap.Soil, SoilSnapshot{
			Name:    config.Name,
			Channel: config.Channel,
			DryV:    config.DryV,
			WetV:    config.WetV,
			Error:   "waiting for first reading",
		})
	}
	finalizeSensorSnapshot(&snap)
	return snap
}

// finalizeSensorSnapshot derives all warning/disconnected states from the
// individual OK flags and their last good timestamps.
func finalizeSensorSnapshot(snap *SensorSnapshot) {
	settling := !snap.startedAt.IsZero() && time.Since(snap.startedAt) < sensorSettleWindow

	snap.DHTStatus = statusFor(snap.DHTOK, snap.dhtLastGood, settling)
	snap.DHTLastGood = snap.dhtLastGood
	// Only once the air sensor has actually answered. Before that the
	// snapshot holds zeros, and 0 °F at 0 % RH is a real pair of numbers
	// that yields a real-looking 0.15 kPa -- a fabricated reading from a
	// sensor that has never read, published through /status to anything
	// scraping it. omitempty then leaves the field out entirely, which is
	// the honest answer.
	snap.VPDkPa = 0
	if snap.dhtLastGood != nil {
		snap.VPDkPa = sensors.VapourPressureDeficitKPa(snap.TemperatureF, snap.HumidityPct)
	}
	snap.VEMLStatus = statusFor(snap.VEMLOK, snap.vemlLastGood, settling)
	snap.ASStatus = statusFor(snap.ASOK, snap.asLastGood, settling)
	for i := range snap.Soil {
		probe := &snap.Soil[i]
		probe.Status = statusFor(probe.OK, probe.LastGood, settling)
		probe.Pegged = probe.OK && outsideCalibration(probe.Voltage, probe.DryV, probe.WetV)
	}

	if len(snap.Soil) > 0 {
		first := snap.Soil[0]
		snap.MoisturePct = first.Percent
		snap.MoistureVoltage = first.Voltage
		snap.MoistureRaw = first.Raw
		snap.MoistureOK = first.OK
		snap.MoistureError = first.Error
	}

	statuses := []string{snap.DHTStatus, snap.VEMLStatus, snap.ASStatus}
	snap.OK = snap.DHTOK && snap.VEMLOK && snap.ASOK
	anyOK := snap.DHTOK || snap.VEMLOK || snap.ASOK
	for _, probe := range snap.Soil {
		statuses = append(statuses, probe.Status)
		snap.OK = snap.OK && probe.OK
		anyOK = anyOK || probe.OK
	}

	// A device that is merely still being read is not a fault, so a snapshot
	// where nothing has failed yet reports "connecting" rather than the
	// "disconnected" a fresh start used to show.
	anyFault := false
	for _, status := range statuses {
		if status == statusWarning || status == statusDisconnected {
			anyFault = true
			break
		}
	}

	switch {
	case snap.OK:
		snap.Status = statusOK
	case !anyFault:
		snap.Status = statusConnecting
	case anyOK:
		snap.Status = statusWarning
	default:
		snap.Status = statusDisconnected
	}
}
