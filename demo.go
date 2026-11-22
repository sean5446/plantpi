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

// demoSampler produces plausible readings without touching hardware.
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

func (d *demoSampler) Sample(now time.Time) SampleResult {
	hour := float64(now.Hour()) + float64(now.Minute())/60
	daylight := math.Max(0, math.Sin((hour-6)/12*math.Pi))
	wave := func(offset float64) float64 {
		return math.Sin(float64(now.Unix())/17 + offset)
	}

	result := SampleResult{
		TemperatureC: 22.0 + 2.5*wave(0),
		HumidityPct:  55 + 8*wave(1.7),
		DHTOK:        true,
	}

	result.Lux = 150 + daylight*12500 + 200*wave(2.3)
	if result.Lux < 0 {
		result.Lux = 0
	}
	result.WhiteCount = uint16(result.Lux / 2)
	result.VEMLOK = true

	result.Channels = make([]uint16, len(as7343ChannelNames))
	for i := range result.Channels {
		name := ""
		if i < len(as7343ChannelNames) {
			name = as7343ChannelNames[i]
		}
		shape, ok := demoSpectrumShape[name]
		if !ok {
			shape = 0.25 // aggregate channels have no single wavelength
		}
		value := shape * (250 + daylight*2600 + 50*wave(float64(i)))
		if value < 0 {
			value = 0
		}
		result.Channels[i] = uint16(value)
	}
	result.ASOK = true

	for i, config := range d.soil {
		target := 0.42 + 0.12*wave(float64(i)+2.1)
		voltage := config.DryV + (config.WetV-config.DryV)*target
		reading := SoilReading{
			Raw:     int16(8000 + 9000*wave(float64(i)+4)),
			Voltage: voltage,
			Percent: moisturePercent(voltage, config.DryV, config.WetV),
			OK:      true,
		}
		if fault, broken := d.faults[i]; broken {
			reading.OK = false
			reading.Error = fault.message
			if fault.stale {
				stale := now.Add(-5 * time.Minute)
				reading.LastGood = &stale
			} else {
				reading.ResetGood = true
			}
		}
		result.Soil = append(result.Soil, reading)
	}

	return result
}

// DemoPlug mirrors the WeMo controller without sending any network traffic.
type DemoPlug struct {
	mu   sync.RWMutex
	snap PlugSnapshot
}

func NewDemoPlug() *DemoPlug {
	return &DemoPlug{
		snap: PlugSnapshot{Name: "Demo WeMo Switch", OK: true, On: false},
	}
}

func (p *DemoPlug) Connect(context.Context) {}

func (p *DemoPlug) State(context.Context) (bool, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.snap.On, nil
}

func (p *DemoPlug) Set(_ context.Context, on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.snap.On = on
	now := time.Now()
	p.snap.LastAction = &now
	return nil
}

func (p *DemoPlug) Snapshot() PlugSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	snap := p.snap
	snap.Status = statusOK
	return snap
}
