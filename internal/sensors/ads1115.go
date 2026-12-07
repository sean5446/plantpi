package sensors

import (
	"fmt"
	"time"

	"periph.io/x/conn/v3/i2c"
)

const (
	adsRegConversion = 0x00
	adsRegConfig     = 0x01
	adsFullScale     = 4.096 // ±4.096 V with gain=1
	adsLSB           = adsFullScale / 32768.0
)

type ADS1115 struct {
	dev *i2cDevice
}

func NewADS1115(bus i2c.Bus, addr uint8) (*ADS1115, error) {
	return &ADS1115{dev: &i2cDevice{bus: bus, addr: uint16(addr)}}, nil
}

// adsConfig starts a single-shot conversion on one single-ended input.
// MUX 0b100..0b111 selects AIN0..AIN3, gain=1 gives ±4.096 V, 128 SPS.
func adsConfig(channel int) uint16 {
	mux := uint16(0b100+channel) << 12
	return 0x8000 | mux | 0x0200 | 0x0100 | 0x0080
}

func (a *ADS1115) Read(channel int) (raw int16, voltage float64, err error) {
	if channel < 0 || channel > 3 {
		return 0, 0, fmt.Errorf("ADS1115 channel %d out of range", channel)
	}

	if err = a.dev.write16BE(adsRegConfig, adsConfig(channel)); err != nil {
		return 0, 0, fmt.Errorf("starting ADS1115 conversion: %w", err)
	}

	deadline := time.Now().Add(100 * time.Millisecond)
	for {
		config, err := a.dev.read16BE(adsRegConfig)
		if err != nil {
			return 0, 0, fmt.Errorf("polling ADS1115: %w", err)
		}
		if config&0x8000 != 0 { // OS=1 means the conversion is complete
			break
		}
		if time.Now().After(deadline) {
			return 0, 0, fmt.Errorf("ADS1115 conversion timed out")
		}
		time.Sleep(time.Millisecond)
	}

	value, err := a.dev.read16BE(adsRegConversion)
	if err != nil {
		return 0, 0, fmt.Errorf("reading ADS1115: %w", err)
	}
	raw = int16(value)
	voltage = float64(raw) * adsLSB
	return raw, voltage, nil
}
