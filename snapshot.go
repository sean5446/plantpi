package main

import "time"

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
}

// SensorSnapshot is a point-in-time copy of all sensor readings. Page requests
// and /status only read this, never the hardware.
type SensorSnapshot struct {
	TemperatureF float64 `json:"temperature_f"`
	HumidityPct  float64 `json:"humidity_pct"`
	DHTOK        bool    `json:"dht11_ok"`
	DHTError     string  `json:"dht11_error,omitempty"`
	DHTStatus    string  `json:"dht11_status"`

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

	dhtLastGood  *time.Time `json:"-"`
	vemlLastGood *time.Time `json:"-"`
	asLastGood   *time.Time `json:"-"`
}

func initialSensorSnapshot(soil []SoilConfig) SensorSnapshot {
	snap := SensorSnapshot{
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
	snap.DHTStatus = statusFor(snap.DHTOK, snap.dhtLastGood)
	snap.VEMLStatus = statusFor(snap.VEMLOK, snap.vemlLastGood)
	snap.ASStatus = statusFor(snap.ASOK, snap.asLastGood)
	for i := range snap.Soil {
		snap.Soil[i].Status = statusFor(snap.Soil[i].OK, snap.Soil[i].LastGood)
	}

	if len(snap.Soil) > 0 {
		first := snap.Soil[0]
		snap.MoisturePct = first.Percent
		snap.MoistureVoltage = first.Voltage
		snap.MoistureRaw = first.Raw
		snap.MoistureOK = first.OK
		snap.MoistureError = first.Error
	}

	allOK := snap.DHTOK && snap.VEMLOK && snap.ASOK
	for _, reading := range snap.Soil {
		allOK = allOK && reading.OK
	}
	snap.OK = allOK
	if allOK {
		snap.Status = statusOK
		return
	}
	anyOK := snap.DHTOK || snap.VEMLOK || snap.ASOK
	for _, reading := range snap.Soil {
		anyOK = anyOK || reading.OK
	}
	if anyOK {
		snap.Status = statusWarning
		return
	}
	snap.Status = statusDisconnected
}
