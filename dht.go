package main

import (
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"periph.io/x/conn/v3/gpio"
	"periph.io/x/conn/v3/gpio/gpioreg"
	"periph.io/x/host/v3"
)

// dhtSensor reads a DHT12 (or DHT11) over the single-wire protocol. The bit
// decoder is deliberately tolerant: real sensors and busy Pi CPUs occasionally
// stretch a pulse past the textbook 26/70 us, and a bad frame is retried rather
// than thrown away as a whole.
type dhtSensor struct {
	pin      gpio.PinIO
	dht12    bool
	lastRead time.Time
}

func newDHTSensor(pinName, kind string) (*dhtSensor, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind != "dht12" && kind != "dht11" {
		return nil, fmt.Errorf("unknown DHT type %q (use dht12 or dht11)", kind)
	}
	if _, err := host.Init(); err != nil {
		return nil, fmt.Errorf("host init: %w", err)
	}
	pin := gpioreg.ByName(pinName)
	if pin == nil {
		return nil, fmt.Errorf("unknown pin %q", pinName)
	}
	if err := pin.Out(gpio.High); err != nil {
		return nil, fmt.Errorf("pin %s: %w", pinName, err)
	}
	return &dhtSensor{
		pin:      pin,
		dht12:    kind == "dht12",
		lastRead: time.Now().Add(-time.Second),
	}, nil
}

func (d *dhtSensor) Close() error { return d.pin.Out(gpio.High) }

type dhtEdge struct {
	level gpio.Level
	dur   time.Duration
}

// ReadRetry makes up to attempts reads, at least 2 s apart as the sensor needs.
func (d *dhtSensor) ReadRetry(attempts int) (humidity, temperature float64, err error) {
	for i := 0; i < attempts; i++ {
		humidity, temperature, err = d.read()
		if err == nil {
			return humidity, temperature, nil
		}
		time.Sleep(2 * time.Second)
	}
	return 0, 0, err
}

func (d *dhtSensor) read() (humidity, temperature float64, err error) {
	if wait := 2*time.Second - time.Since(d.lastRead); wait > 0 {
		time.Sleep(wait)
	}
	d.lastRead = time.Now()

	// Edge capture is timing critical; keep the GC out of the way.
	gc := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(gc)

	_ = d.pin.Out(gpio.Low)
	time.Sleep(18 * time.Millisecond)
	if err := d.pin.In(gpio.PullUp, gpio.NoEdge); err != nil {
		_ = d.pin.Out(gpio.High)
		return 0, 0, fmt.Errorf("pin input: %w", err)
	}

	edges := make([]dhtEdge, 0, 84)
	prev := d.pin.Read()
	cur := prev
	for i := 0; i < cap(edges); i++ {
		start := time.Now()
		for prev == cur && time.Since(start) < 2*time.Millisecond {
			cur = d.pin.Read()
		}
		edges = append(edges, dhtEdge{prev, time.Since(start)})
		prev = cur
	}
	_ = d.pin.Out(gpio.High)

	start := -1
	for i := 0; i+1 < len(edges); i++ {
		if edges[i].level == gpio.Low && edges[i].dur >= 50*time.Microsecond &&
			edges[i+1].level == gpio.High && edges[i+1].dur >= 50*time.Microsecond {
			start = i + 2
			break
		}
	}
	if start < 0 || start+80 > len(edges) {
		return 0, 0, fmt.Errorf("no DHT response")
	}

	var b [5]uint8
	for i := 0; i < 40; i++ {
		lo, hi := edges[start+2*i], edges[start+2*i+1]
		if lo.level != gpio.Low || hi.level != gpio.High ||
			lo.dur < 20*time.Microsecond || lo.dur > 100*time.Microsecond ||
			hi.dur > 150*time.Microsecond {
			return 0, 0, fmt.Errorf("bad DHT bit %d (%v/%v)", i, lo.dur, hi.dur)
		}
		b[i/8] <<= 1
		if hi.dur > 45*time.Microsecond {
			b[i/8]++
		}
	}
	if sum := b[0] + b[1] + b[2] + b[3]; sum != b[4] {
		return 0, 0, fmt.Errorf("DHT checksum %02x != %02x", sum, b[4])
	}

	rawH := uint16(b[0])<<8 | uint16(b[1])
	rawT := uint16(b[2])<<8 | uint16(b[3])
	if d.dht12 { // tenths of a unit, with a sign bit on temperature
		humidity = float64(rawH) / 10
		temperature = float64(rawT&0x7fff) / 10
		if rawT&0x8000 != 0 {
			temperature = -temperature
		}
	} else { // DHT11 uses whole bytes; the high byte is the integer part
		humidity, temperature = float64(b[0]), float64(b[2])
	}
	if humidity < 0 || humidity > 100 || temperature < -40 || temperature > 80 {
		return 0, 0, fmt.Errorf("DHT values out of range: %.1f%% / %.1fC", humidity, temperature)
	}
	return humidity, temperature, nil
}
