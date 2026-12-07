package sensors

import (
	"encoding/binary"
	"math"
	"testing"

	"periph.io/x/conn/v3/physic"
)

// fakeBus is a minimal i2c.Bus backed by a register map. It lets the drivers
// be exercised without a Pi.
type fakeBus struct {
	regs      map[byte]uint16
	bigEndian bool
}

func newFakeBus() *fakeBus {
	return &fakeBus{regs: map[byte]uint16{}}
}

func (b *fakeBus) String() string                  { return "fake" }
func (b *fakeBus) SetSpeed(physic.Frequency) error { return nil }

func (b *fakeBus) Tx(addr uint16, w, r []byte) error {
	if len(w) == 0 {
		return nil
	}
	reg := w[0]
	switch len(w) {
	case 2:
		b.regs[reg] = uint16(w[1])
	case 3:
		if b.bigEndian {
			b.regs[reg] = binary.BigEndian.Uint16(w[1:])
		} else {
			b.regs[reg] = binary.LittleEndian.Uint16(w[1:])
		}
	}
	switch len(r) {
	case 1:
		r[0] = byte(b.regs[reg])
	case 2:
		if b.bigEndian {
			binary.BigEndian.PutUint16(r, b.regs[reg])
		} else {
			binary.LittleEndian.PutUint16(r, b.regs[reg])
		}
	}
	return nil
}

func TestADS1115Read(t *testing.T) {
	bus := newFakeBus()
	bus.bigEndian = true
	const raw = 12345
	bus.regs[adsRegConversion] = uint16(raw)

	adc, err := NewADS1115(bus, 0x48)
	if err != nil {
		t.Fatal(err)
	}
	gotRaw, voltage, err := adc.Read(0)
	if err != nil {
		t.Fatal(err)
	}
	if gotRaw != raw {
		t.Errorf("raw = %d, want %d", gotRaw, raw)
	}
	if want := float64(raw) * adsLSB; math.Abs(voltage-want) > 1e-9 {
		t.Errorf("voltage = %v, want %v", voltage, want)
	}
	if _, _, err := adc.Read(4); err == nil {
		t.Error("channel 4 should be out of range")
	}
}

func TestVEML7700Read(t *testing.T) {
	bus := newFakeBus()
	bus.regs[0x04] = 1000 // ALS
	bus.regs[0x05] = 42   // white

	veml, err := NewVEML7700(bus)
	if err != nil {
		t.Fatal(err)
	}
	lux, white, err := veml.Read()
	if err != nil {
		t.Fatal(err)
	}
	if want := 1000 * veml7700LuxPerCount; math.Abs(lux-want) > 1e-9 {
		t.Errorf("lux = %v, want %v", lux, want)
	}
	if white != 42 {
		t.Errorf("white = %d, want 42", white)
	}
}

func TestADSConfigSelectsChannel(t *testing.T) {
	base := adsConfig(0)
	for channel := 1; channel < 4; channel++ {
		if adsConfig(channel) == base {
			t.Errorf("channel %d config matches channel 0", channel)
		}
	}
}
