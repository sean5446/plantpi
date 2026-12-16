package sensors

import (
	"fmt"
	"runtime/debug"
	"time"

	"periph.io/x/conn/v3/gpio"
	"periph.io/x/host/v3"
)

// DHT reads an AM2302/DHT22 (or DHT11) over the single-wire protocol. The bit
// decoder is deliberately tolerant: real sensors and busy CPUs occasionally
// stretch a pulse past the textbook 26/70 us, and a bad frame is retried rather
// than thrown away as a whole.
type DHT struct {
	pin gpio.PinIO
	// pinName is how the pin was asked for. A line the kernel never named
	// reports an empty Name(), so this is the only thing worth showing.
	pinName string
	kind    string
	// pull is what the line is biased with while reading. It starts as the
	// internal pull-up and drops to PullNoChange for good on a board whose
	// driver cannot set bias. See configureInput.
	pull     gpio.Pull
	lastRead time.Time
}

func NewDHT(pinName, kind string) (*DHT, error) {
	kind, err := NormalizeAirKind(kind)
	if err != nil {
		return nil, err
	}
	if AirKindIsI2C(kind) {
		return nil, fmt.Errorf("%s is not a one-wire sensor", kind)
	}
	if _, err := host.Init(); err != nil {
		return nil, fmt.Errorf("host init: %w", err)
	}
	pin := resolvePin(pinName)
	if pin == nil {
		return nil, fmt.Errorf("unknown pin %q", pinName)
	}
	if err := pin.Out(gpio.High); err != nil {
		return nil, fmt.Errorf("pin %s: %w", pinName, err)
	}
	return &DHT{
		pin:      pin,
		pinName:  pinName,
		kind:     kind,
		pull:     gpio.PullUp,
		lastRead: time.Now().Add(-time.Second),
	}, nil
}

func (d *DHT) Close() error { return d.pin.Out(gpio.High) }

// configureInput turns the line around to read the sensor's reply.
//
// The internal pull-up is asked for first because it holds the idle line high
// where a board offers one. Not every driver does: periph's sysfs GPIO has no
// way to set bias at all, and on an Allwinner board that is the driver you
// get. That is not fatal, because a DHT needs an external pull-up on the data
// line regardless -- the internal one was always belt and braces. So fall
// back once and remember it, rather than failing every reading for the life
// of the process on a board that is never going to support it.
func (d *DHT) configureInput() error {
	err := d.pin.In(d.pull, gpio.NoEdge)
	if err == nil || d.pull == gpio.PullNoChange {
		return err
	}
	d.pull = gpio.PullNoChange
	return d.pin.In(d.pull, gpio.NoEdge)
}

// Describe names the part and the pin it is bit-banged on, since on a
// one-wire sensor the pin is half of what can be wrong.
func (d *DHT) Describe() string {
	return d.kind + " on " + DescribePin(d.pin, d.pinName)
}

type dhtEdge struct {
	level gpio.Level
	dur   time.Duration
}

// ReadRetry makes up to attempts reads, at least 2 s apart as the sensor needs.
func (d *DHT) ReadRetry(attempts int) (humidity, temperature float64, err error) {
	for i := 0; i < attempts; i++ {
		humidity, temperature, err = d.read()
		if err == nil {
			return humidity, temperature, nil
		}
		time.Sleep(2 * time.Second)
	}
	return 0, 0, err
}

func (d *DHT) read() (humidity, temperature float64, err error) {
	if wait := 2*time.Second - time.Since(d.lastRead); wait > 0 {
		time.Sleep(wait)
	}
	d.lastRead = time.Now()

	// Edge capture is timing critical; keep the GC out of the way.
	gc := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(gc)

	_ = d.pin.Out(gpio.Low)
	time.Sleep(18 * time.Millisecond)
	if err := d.configureInput(); err != nil {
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
	return decodeDHT(b, d.kind)
}

// decodeDHT turns the five bytes off the wire into readings. Split out from
// the edge capture above because the capture needs a sensor and a microsecond
// clock, while this needs neither and carries all of the arithmetic that can
// be silently wrong.
func decodeDHT(b [5]uint8, kind string) (humidity, temperature float64, err error) {
	// The checksum is the low byte of the sum, so uint8 arithmetic wrapping
	// here is the specified behaviour rather than an overflow.
	if sum := b[0] + b[1] + b[2] + b[3]; sum != b[4] {
		return 0, 0, fmt.Errorf("DHT checksum %02x != %02x", sum, b[4])
	}
	switch kind {
	case KindDHT11:
		// Whole units in the integer bytes; the decimal bytes are zero.
		humidity, temperature = float64(b[0]), float64(b[2])
	default:
		// Tenths, as 16-bit words, with the sign in the temperature's top bit.
		rawH := uint16(b[0])<<8 | uint16(b[1])
		rawT := uint16(b[2])<<8 | uint16(b[3])
		humidity = float64(rawH) / 10
		temperature = float64(rawT&0x7fff) / 10
		if rawT&0x8000 != 0 {
			temperature = -temperature
		}
	}
	// The range check is the backstop against decoding a frame as the wrong
	// format: a swapped encoding usually lands far outside these bounds.
	if humidity < 0 || humidity > 100 || temperature < -40 || temperature > 80 {
		return 0, 0, fmt.Errorf("DHT values out of range: %.1f%% / %.1fC", humidity, temperature)
	}
	return humidity, temperature, nil
}
