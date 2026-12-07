package sensors

import (
	"encoding/binary"

	"periph.io/x/conn/v3/i2c"
)

// i2cDevice is a small register-access helper for the two I2C light sensors.
// Both expose little-endian 8/16-bit registers addressed by a single byte.
type i2cDevice struct {
	bus  i2c.Bus
	addr uint16
}

func (d *i2cDevice) read8(reg byte) (byte, error) {
	var buf [1]byte
	if err := d.bus.Tx(d.addr, []byte{reg}, buf[:]); err != nil {
		return 0, err
	}
	return buf[0], nil
}

func (d *i2cDevice) write8(reg, value byte) error {
	return d.bus.Tx(d.addr, []byte{reg, value}, nil)
}

func (d *i2cDevice) read16(reg byte) (uint16, error) {
	var buf [2]byte
	if err := d.bus.Tx(d.addr, []byte{reg}, buf[:]); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(buf[:]), nil
}

func (d *i2cDevice) write16(reg byte, value uint16) error {
	buf := []byte{reg, 0, 0}
	binary.LittleEndian.PutUint16(buf[1:], value)
	return d.bus.Tx(d.addr, buf, nil)
}

// The ADS1115 uses big-endian registers, unlike the two light sensors.
func (d *i2cDevice) read16BE(reg byte) (uint16, error) {
	var buf [2]byte
	if err := d.bus.Tx(d.addr, []byte{reg}, buf[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(buf[:]), nil
}

func (d *i2cDevice) write16BE(reg byte, value uint16) error {
	buf := []byte{reg, 0, 0}
	binary.BigEndian.PutUint16(buf[1:], value)
	return d.bus.Tx(d.addr, buf, nil)
}

func (d *i2cDevice) readBytes(reg byte, n int) ([]byte, error) {
	buf := make([]byte, n)
	if err := d.bus.Tx(d.addr, []byte{reg}, buf); err != nil {
		return nil, err
	}
	return buf, nil
}
