package main

import (
	"context"
	"math"
	"sync"
	"time"
)

// demoSpectrumShape gives the simulated grow light a blue-and-red heavy
// spectrum, so the chart shows a useful shape instead of a flat row.
var demoSpectrumShape = map[string]float64{
	"F1 405nm":  0.35,
	"F2 425nm":  0.45,
	"FZ 450nm":  0.75,
	"F3 475nm":  0.55,
	"F4 515nm":  0.35,
	"F5 550nm":  0.40,
	"FY 555nm":  0.42,
	"FXL 600nm": 0.75,
	"F6 640nm":  0.92,
	"F7 690nm":  0.68,
	"F8 745nm":  0.25,
	"NIR 855nm": 0.15,
}

type demoFault struct {
	message string
	stale   bool
}

type demoSampler struct {
	soil   []SoilConfig
	faults map[int]demoFault
}

func NewDemoSampler(soil []SoilConfig, faults bool) *demoSampler {
	d := &demoSampler{soil: soil}
	if faults {
		d.faults = map[int]demoFault{
			2: {message: "demo: probe disconnected"},
			3: {message: "demo: reading is stale", stale: true},
		}
	}
	return d
}

func (d *demoSampler) Close() error { return nil }

// Sample writes demo values straight into the snapshot, just like the hardware
// sampler. The Sensor holds the lock and derives all statuses afterwards.
func (d *demoSampler) Sample(snap *SensorSnapshot, now time.Time, kinds sampleKind) {
	hour := float64(now.Hour()) + float64(now.Minute())/60
	daylight := math.Max(0, math.Sin((hour-6)/12*math.Pi))
	wave := func(offset float64) float64 {
		return math.Sin(float64(now.Unix())/17 + offset)
	}

	if kinds&sampleDHT != 0 {
		snap.TemperatureF = toF(22.0 + 2.5*wave(0))
		snap.HumidityPct = 55 + 8*wave(1.7)
		markOK(&snap.DHTOK, &snap.DHTError, &snap.dhtLastGood, now)
	}

	if kinds&sampleLight != 0 {
		snap.Lux = 150 + daylight*12500 + 200*wave(2.3)
		if snap.Lux < 0 {
			snap.Lux = 0
		}
		snap.WhiteCount = uint16(snap.Lux / 2)
		markOK(&snap.VEMLOK, &snap.VEMLError, &snap.vemlLastGood, now)
	}

	if kinds&sampleSpectrum != 0 {
		channels := make([]uint16, len(as7343ChannelNames))
		for i := range channels {
			shape, ok := demoSpectrumShape[as7343ChannelNames[i]]
			if !ok {
				shape = 0.25 // aggregate channels have no single wavelength
			}
			value := shape * (250 + daylight*2600 + 50*wave(float64(i)))
			if value < 0 {
				value = 0
			}
			channels[i] = uint16(value)
		}
		snap.Channels = channels
		markOK(&snap.ASOK, &snap.ASError, &snap.asLastGood, now)
	}

	if kinds&sampleSoil == 0 {
		return
	}
	if d.faults != nil {
		// The demo faults exist to show what a broken probe looks like, so
		// skip the startup grace that would otherwise report them as still
		// connecting for the first couple of minutes.
		snap.startedAt = time.Time{}
	}
	for i, config := range d.soil {
		if i >= len(snap.Soil) {
			break
		}
		reading := &snap.Soil[i]
		target := 0.42 + 0.12*wave(float64(i)+2.1)
		voltage := config.DryV + (config.WetV-config.DryV)*target
		reading.Raw = int16(8000 + 9000*wave(float64(i)+4))
		reading.Voltage = voltage
		reading.Percent = moisturePercent(voltage, config.DryV, config.WetV)
		markOK(&reading.OK, &reading.Error, &reading.LastGood, now)
		if fault, broken := d.faults[i]; broken {
			markErr(&reading.OK, &reading.Error, fault.message)
			if fault.stale {
				stale := now.Add(-5 * time.Minute)
				reading.LastGood = &stale
			} else {
				reading.LastGood = nil
			}
		}
	}
}

// demoPlugDriver stands in for a real plug without sending network traffic.
// It goes through PlugController like every other driver, so demo mode
// exercises the same retry and status code the hardware path uses.
type demoPlugDriver struct {
	mu sync.RWMutex
	on bool
}

func NewDemoPlugDriver() *demoPlugDriver { return &demoPlugDriver{} }

func (d *demoPlugDriver) Kind() string { return "demo" }

func (d *demoPlugDriver) Open(context.Context) (string, error) {
	return "Demo WeMo Switch", nil
}

func (d *demoPlugDriver) State(context.Context) (bool, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.on, nil
}

func (d *demoPlugDriver) Set(_ context.Context, on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.on = on
	return nil
}
