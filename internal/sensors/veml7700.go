package sensors

import (
	"fmt"
	"time"

	"periph.io/x/conn/v3/i2c"
)

// VEML7700Addr is the fixed I2C address of the VEML7700.
const VEML7700Addr = 0x10

// With 1/8 gain and a 100 ms integration time, one ALS count is 0.5376 lux.
// This mirrors the resolution calculation in Adafruit's CircuitPython driver.
const veml7700LuxPerCount = 0.5376

type VEML7700 struct {
	dev *i2cDevice
}

func NewVEML7700(bus i2c.Bus) (*VEML7700, error) {
	dev := &i2cDevice{bus: bus, addr: VEML7700Addr}

	// ALS_CONF_0: gain 1/8 (bits 12:11), integration 100 ms (bits 9:6),
	// interrupts off, ALS not shut down. Lowest gain avoids saturation at init.
	conf := uint16(0x02 << 11)
	if err := dev.write16(0x00, conf); err != nil {
		return nil, fmt.Errorf("configuring VEML7700: %w", err)
	}

	time.Sleep(10 * time.Millisecond)
	return &VEML7700{dev: dev}, nil
}

func (v *VEML7700) Read() (lux float64, white uint16, err error) {
	als, err := v.dev.read16(0x04)
	if err != nil {
		return 0, 0, fmt.Errorf("reading VEML7700 ALS: %w", err)
	}

	white, err = v.dev.read16(0x05)
	if err != nil {
		return 0, 0, fmt.Errorf("reading VEML7700 white channel: %w", err)
	}

	return veml7700LuxPerCount * float64(als), white, nil
}
