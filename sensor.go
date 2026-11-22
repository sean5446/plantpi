package main

import (
	"context"
	"sync"
	"time"
)

const (
	statusOK           = "ok"
	statusWarning      = "warning"
	statusDisconnected = "disconnected"
)

// toF converts the sensor's native Celsius reading for the dashboard and JSON.
func toF(c float64) float64 { return c*9/5 + 32 }

func statusFor(ok bool, lastGood *time.Time) string {
	if ok {
		return statusOK
	}
	if lastGood != nil {
		return statusWarning
	}
	return statusDisconnected
}

// sampleKind selects which devices a cycle should refresh. Each sensor has its
// own interval in Settings, so the loop only wakes the devices that are due.
type sampleKind uint8

const (
	sampleDHT sampleKind = 1 << iota
	sampleLight
	sampleSpectrum
	sampleSoil
	sampleAll = sampleDHT | sampleLight | sampleSpectrum | sampleSoil
)

// Intervals are the per-device polling periods. The DHT needs at least 2s
// between reads; the others can safely be much slower.
type Intervals struct {
	DHT      time.Duration
	Light    time.Duration
	Spectrum time.Duration
	Soil     time.Duration
}

func (iv Intervals) min() time.Duration {
	smallest := iv.DHT
	for _, d := range []time.Duration{iv.Light, iv.Spectrum, iv.Soil} {
		if d < smallest {
			smallest = d
		}
	}
	if smallest < time.Second {
		smallest = time.Second
	}
	return smallest
}

// source produces readings. The Sensor owns the lock and the status rules;
// sources only write values and OK/error flags into the snapshot.
type source interface {
	Sample(snap *SensorSnapshot, now time.Time, kinds sampleKind)
	Close() error
}

func markOK(ok *bool, errField *string, lastGood **time.Time, now time.Time) {
	*ok, *errField = true, ""
	*lastGood = &now
}

func markErr(ok *bool, errField *string, message string) {
	*ok, *errField = false, message
}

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

// Sensor owns the snapshot and the sampling loop. It does not know where the
// readings come from — that is the source's job.
type Sensor struct {
	source source

	mu      sync.RWMutex
	snap    SensorSnapshot
	iv      Intervals
	changed chan struct{}
}

func NewSensor(src source, soil []SoilConfig) *Sensor {
	return &Sensor{
		source:  src,
		snap:    initialSensorSnapshot(soil),
		changed: make(chan struct{}, 1),
	}
}

// SetIntervals can be called at runtime by the config page. The sampling loop
// resets its ticker when changed fires.
func (s *Sensor) SetIntervals(iv Intervals) {
	if iv.DHT < 2*time.Second {
		iv.DHT = 2 * time.Second
	}
	for _, d := range []*time.Duration{&iv.Light, &iv.Spectrum, &iv.Soil} {
		if *d < time.Second {
			*d = time.Second
		}
	}
	s.mu.Lock()
	s.iv = iv
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *Sensor) Intervals() Intervals {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.iv
}

func (s *Sensor) update(fn func(*SensorSnapshot)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.snap)
}

// SampleNow refreshes the requested devices immediately. With no argument it
// refreshes everything, which is what tests and startup use.
func (s *Sensor) SampleNow(kinds ...sampleKind) {
	selected := sampleAll
	if len(kinds) > 0 {
		selected = 0
		for _, kind := range kinds {
			selected |= kind
		}
	}
	now := time.Now()
	s.update(func(sn *SensorSnapshot) {
		s.source.Sample(sn, now, selected)
		finalizeSensorSnapshot(sn)
		if sn.OK {
			sn.UpdatedAt = &now
		}
	})
}

// Run wakes at the shortest configured interval and refreshes only devices
// whose own interval has elapsed. Devices stay sequentially sampled, so the
// shared I²C bus and DHT timing are never contended.
func (s *Sensor) Run(ctx context.Context, iv Intervals) {
	s.SetIntervals(iv)
	s.SampleNow(sampleAll)
	iv = s.Intervals()
	base := iv.min()
	ticker := time.NewTicker(base)
	defer ticker.Stop()

	now := time.Now()
	last := map[sampleKind]time.Time{
		sampleDHT: now, sampleLight: now, sampleSpectrum: now, sampleSoil: now,
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.changed:
			iv = s.Intervals()
			base = iv.min()
			ticker.Reset(base)
		case <-ticker.C:
			now := time.Now()
			var due sampleKind
			for _, item := range []struct {
				kind  sampleKind
				every time.Duration
			}{
				{sampleDHT, iv.DHT}, {sampleLight, iv.Light},
				{sampleSpectrum, iv.Spectrum}, {sampleSoil, iv.Soil},
			} {
				if now.Sub(last[item.kind]) >= item.every {
					due |= item.kind
					last[item.kind] = now
				}
			}
			if due != 0 {
				s.SampleNow(due)
			}
		}
	}
}

func (s *Sensor) Snapshot() SensorSnapshot {
	s.mu.RLock()
	snap := s.snap
	s.mu.RUnlock()
	prepareSnapshot(&snap)
	return snap
}

func prepareSnapshot(snap *SensorSnapshot) {
	snap.Channels = append([]uint16(nil), snap.Channels...)
	snap.Soil = append([]SoilSnapshot(nil), snap.Soil...)
	if snap.UpdatedAt != nil {
		age := int(time.Since(*snap.UpdatedAt).Seconds())
		if age < 0 {
			age = 0
		}
		snap.AgeSeconds = &age
	}
}
