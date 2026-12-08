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
	// statusConnecting covers the first seconds after start, while discovery
	// is still running. It is not a fault, so it raises no warning.
	statusConnecting = "connecting"
)

// sensorSettleWindow is how long after startup a sensor that has not produced
// a reading yet is called "connecting" rather than "disconnected". Sampling is
// sequential and the slowest default interval is five minutes, but every
// device is read once on the first cycle, so a couple of minutes covers a slow
// or retrying first read without hiding genuinely absent hardware for long.
const sensorSettleWindow = 2 * time.Minute

// toF converts the sensor's native Celsius reading for the dashboard and JSON.
func toF(c float64) float64 { return c*9/5 + 32 }

// statusFor turns one device's flags into its reported status. settling says
// the process started recently enough that "no reading yet" is more likely to
// mean "not read yet" than "not there", which keeps a restart from painting
// the dashboard red before the first sampling cycle has finished.
func statusFor(ok bool, lastGood *time.Time, settling bool) string {
	if ok {
		return statusOK
	}
	if lastGood != nil {
		return statusWarning
	}
	if settling {
		return statusConnecting
	}
	return statusDisconnected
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
