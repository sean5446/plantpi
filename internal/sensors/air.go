package sensors

import (
	"fmt"
	"strings"

	"periph.io/x/conn/v3/i2c"
)

// AirSensor reports air temperature and relative humidity. It exists so the
// rest of plantpi does not care which part is fitted: a one-wire DHT bit-banged
// on a GPIO and an I2C sensor are very different to talk to, and that
// difference stops here.
//
// It matters more than it looks on boards that are not a Raspberry Pi. The
// one-wire protocol needs 26us and 70us pulses told apart from userspace, which
// relies on memory-mapped GPIO that periph only provides for a handful of SoCs;
// everywhere else it falls back to a syscall per sample. An I2C part sidesteps
// the timing entirely, so being able to swap is the difference between a board
// working and not.
type AirSensor interface {
	// ReadRetry returns relative humidity (%) and temperature (degrees C),
	// making up to attempts tries.
	ReadRetry(attempts int) (humidity, temperature float64, err error)
	// Describe names the part for the dashboard and the logs.
	Describe() string
	Close() error
}

// The supported parts. A sensor is named for the frame it puts on the wire
// rather than for what is printed on its case, because the formats below are
// genuinely different encodings and reading one as another does not fail
// loudly: it produces plausible-looking numbers, which is the worst way for a
// sensor to be wrong.
const (
	// KindAM2302 is the AM2302 / DHT22 one-wire frame: humidity and
	// temperature each a 16-bit count of tenths, sign in the top bit of the
	// temperature word. 30.2% arrives as 0x012E.
	KindAM2302 = "am2302"
	// KindDHT11 is the DHT11 one-wire frame: whole units in the integer
	// bytes, decimal bytes left at zero.
	KindDHT11 = "dht11"
	// KindSHT4x is the Sensirion SHT40/41/45 over I2C.
	KindSHT4x = "sht4x"
)

// airKinds lists every accepted spelling against its canonical name. Aliases
// are here because the same part is sold under several names, and a user
// should not have to know which one this project picked.
var airKinds = map[string]string{
	"am2302": KindAM2302,
	"dht22":  KindAM2302,
	"dht11":  KindDHT11,
	"sht4x":  KindSHT4x,
	"sht40":  KindSHT4x,
	"sht41":  KindSHT4x,
	"sht45":  KindSHT4x,
}

// NormalizeAirKind maps a user-supplied sensor name onto a supported part, so
// the flag and the driver cannot disagree about what is connected.
//
// dht12 is rejected rather than quietly accepted. A DHT12 puts an integer byte
// and a decimal byte on the wire, which is neither one-wire format above, and
// plantpi has no decoder for it that has been checked against real hardware.
// An unsupported sensor should say so at startup instead of reporting numbers
// nobody has reason to trust.
func NormalizeAirKind(name string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(name))
	if kind, ok := airKinds[clean]; ok {
		return kind, nil
	}
	if clean == "dht12" {
		return "", fmt.Errorf("the DHT12 frame is not supported: its one-wire format is an integer and a decimal byte, not the AM2302's tenths, and plantpi has no decoder for it checked against real hardware")
	}
	return "", fmt.Errorf("unknown air sensor %q (use am2302, dht22, dht11, or sht4x)", name)
}

// AirKindIsI2C reports whether a part lives on the I2C bus rather than on a
// GPIO. Callers need this to know whether a failed bus is fatal to the air
// reading or merely irrelevant to it.
func AirKindIsI2C(kind string) bool { return kind == KindSHT4x }

// NewAirSensor builds the configured part. bus may be nil when no I2C bus
// could be opened, which is only a problem for the parts that need one.
func NewAirSensor(kind, pin string, bus i2c.Bus) (AirSensor, error) {
	kind, err := NormalizeAirKind(kind)
	if err != nil {
		return nil, err
	}
	if AirKindIsI2C(kind) {
		if bus == nil {
			return nil, fmt.Errorf("%s needs an I2C bus", kind)
		}
		return NewSHT4x(bus)
	}
	return NewDHT(pin, kind)
}
