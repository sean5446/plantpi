package sensors

import (
	"fmt"
	"time"

	"periph.io/x/conn/v3/i2c"
)

// SHT4xAddr is the Sensirion SHT40/41/45 address. A few variants ship on 0x45
// instead; this project wires the common one.
const SHT4xAddr uint16 = 0x44

const (
	// sht4xMeasureHigh is the high-precision measurement command. Precision
	// costs milliseconds and microamps, neither of which matters when a
	// reading is taken once a minute.
	sht4xMeasureHigh = 0xFD
	// sht4xMeasureDelay is how long the sensor needs before the result can
	// be read. The datasheet allows 8.3ms at high precision; the margin
	// here is free at this sampling rate.
	sht4xMeasureDelay = 15 * time.Millisecond
)

// SHT4x reads a Sensirion SHT40/41/45 over I2C.
//
// Unlike a one-wire DHT this needs no microsecond timing from userspace, which
// is what makes it usable on boards where periph has no memory-mapped GPIO
// driver. Every reading is also CRC-protected, so a marginal bus fails loudly
// rather than returning a plausible wrong number -- the failure mode that
// makes a quietly miswired sensor so hard to notice.
type SHT4x struct {
	bus  i2c.Bus
	addr uint16
}

func NewSHT4x(bus i2c.Bus) (*SHT4x, error) {
	if bus == nil {
		return nil, fmt.Errorf("sht4x: no I2C bus")
	}
	return &SHT4x{bus: bus, addr: SHT4xAddr}, nil
}

func (s *SHT4x) Close() error { return nil }

func (s *SHT4x) Describe() string {
	return fmt.Sprintf("sht4x on I2C 0x%02x", s.addr)
}

// ReadRetry makes up to attempts measurements. A failed CRC is usually a
// one-off on a long or noisy bus, so it is worth another try before the
// dashboard is told the sensor is unhealthy.
func (s *SHT4x) ReadRetry(attempts int) (humidity, temperature float64, err error) {
	if attempts < 1 {
		attempts = 1
	}
	for i := 0; i < attempts; i++ {
		humidity, temperature, err = s.read()
		if err == nil {
			return humidity, temperature, nil
		}
		time.Sleep(sht4xMeasureDelay)
	}
	return 0, 0, err
}

// read triggers one measurement and collects it.
//
// The command and the result are two separate transactions with a wait in
// between, not one transaction with a repeated start: the sensor is still
// converting and will not ACK a read until it has finished. That is why this
// does not use the i2cDevice register helper, which issues both halves back to
// back.
func (s *SHT4x) read() (humidity, temperature float64, err error) {
	if err := s.bus.Tx(s.addr, []byte{sht4xMeasureHigh}, nil); err != nil {
		return 0, 0, fmt.Errorf("sht4x measure: %w", err)
	}
	time.Sleep(sht4xMeasureDelay)

	var buf [6]byte
	if err := s.bus.Tx(s.addr, nil, buf[:]); err != nil {
		return 0, 0, fmt.Errorf("sht4x read: %w", err)
	}
	return decodeSHT4x(buf)
}

// decodeSHT4x turns the six bytes off the bus into readings. Split out from
// the transaction above so the arithmetic, which is the part that can be
// silently wrong, can be tested without a sensor.
//
// The frame is temperature first, then humidity, each a 16-bit big-endian
// word followed by its own CRC.
func decodeSHT4x(buf [6]byte) (humidity, temperature float64, err error) {
	if got, want := buf[2], sht4xCRC(buf[0:2]); got != want {
		return 0, 0, fmt.Errorf("sht4x temperature CRC %02x != %02x", got, want)
	}
	if got, want := buf[5], sht4xCRC(buf[3:5]); got != want {
		return 0, 0, fmt.Errorf("sht4x humidity CRC %02x != %02x", got, want)
	}
	tTicks := float64(uint16(buf[0])<<8 | uint16(buf[1]))
	hTicks := float64(uint16(buf[3])<<8 | uint16(buf[4]))

	temperature = -45 + 175*tTicks/65535
	humidity = -6 + 125*hTicks/65535
	// The raw humidity transfer function overshoots slightly at both ends,
	// so the datasheet has it clipped rather than reported as -0.4% or
	// 100.3%. Temperature is left alone: there is nothing to clip it to.
	if humidity < 0 {
		humidity = 0
	}
	if humidity > 100 {
		humidity = 100
	}
	return humidity, temperature, nil
}

// sht4xCRC is Sensirion's CRC-8: polynomial 0x31, initialised to 0xFF, over
// each 16-bit word.
func sht4xCRC(data []byte) byte {
	crc := byte(0xFF)
	for _, b := range data {
		crc ^= b
		for i := 0; i < 8; i++ {
			if crc&0x80 != 0 {
				crc = crc<<1 ^ 0x31
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
