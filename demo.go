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

// DemoSensor generates plausible readings so the dashboard can be reviewed
// without any Pi hardware attached.
type DemoSensor struct {
	soil   []SoilConfig
	faults bool

	mu   sync.RWMutex
	snap SensorSnapshot
}

func NewDemoSensor(soil []SoilConfig, faults bool) *DemoSensor {
	snap := initialSensorSnapshot(soil)
	d := &DemoSensor{soil: soil, faults: faults, snap: snap}
	d.refresh(time.Now())
	return d
}

func (d *DemoSensor) Run(ctx context.Context, interval time.Duration) {
	if interval < time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		d.refresh(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *DemoSensor) refresh(now time.Time) {
	hour := float64(now.Hour()) + float64(now.Minute())/60
	daylight := math.Max(0, math.Sin((hour-6)/12*math.Pi))
	wave := func(offset float64) float64 {
		return math.Sin(float64(now.Unix())/17 + offset)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	snap := &d.snap
	snap.TemperatureC = 22.0 + 2.5*wave(0)
	snap.HumidityPct = 55 + 8*wave(1.7)
	snap.DHTOK = true
	snap.DHTError = ""
	stamp := now
	snap.dhtLastGood = &stamp

	snap.Lux = 150 + daylight*12500 + 200*wave(2.3)
	if snap.Lux < 0 {
		snap.Lux = 0
	}
	snap.WhiteCount = uint16(snap.Lux / 2)
	snap.VEMLOK = true
	snap.VEMLError = ""
	snap.vemlLastGood = &stamp

	channels := make([]uint16, len(as7343ChannelNames))
	for i := range channels {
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
		channels[i] = uint16(value)
	}
	snap.Channels = channels
	snap.ASOK = true
	snap.ASError = ""
	snap.asLastGood = &stamp

	for i, config := range d.soil {
		reading := &snap.Soil[i]
		reading.Raw = int16(8000 + 9000*wave(float64(i)+4))
		target := 0.42 + 0.12*wave(float64(i)+2.1)
		reading.Voltage = config.DryV + (config.WetV-config.DryV)*target
		reading.Percent = moisturePercent(reading.Voltage, config.DryV, config.WetV)
		reading.OK = true
		reading.Error = ""
		reading.LastGood = &stamp

		if d.faults && i == 2 {
			reading.OK = false
			reading.Error = "demo: probe disconnected"
			reading.LastGood = nil
		}
		if d.faults && i == 3 {
			reading.OK = false
			reading.Error = "demo: reading is stale"
			stale := now.Add(-5 * time.Minute)
			reading.LastGood = &stale
		}
	}

	snap.UpdatedAt = &stamp
	finalizeSensorSnapshot(snap)
}

func (d *DemoSensor) Snapshot() SensorSnapshot {
	d.mu.RLock()
	snap := d.snap
	d.mu.RUnlock()
	prepareSnapshot(&snap)
	return snap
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
