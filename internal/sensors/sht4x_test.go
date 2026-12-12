package sensors

import (
	"errors"
	"math"
	"testing"

	"periph.io/x/conn/v3/physic"
)

// sht4xFake is a command/response I2C bus. The register-map fake used by the
// other drivers cannot stand in here: the SHT4x is not register-addressed, and
// its command and result are two separate transactions.
type sht4xFake struct {
	reply    [6]byte
	err      error
	commands []byte
	reads    int
	combined int // transactions that both wrote and read
}

func (f *sht4xFake) String() string                  { return "sht4x-fake" }
func (f *sht4xFake) SetSpeed(physic.Frequency) error { return nil }

func (f *sht4xFake) Tx(addr uint16, w, r []byte) error {
	// The attempt is recorded before any failure, the way a real bus has
	// already put the command on the wire before it reports an error.
	if len(w) > 0 && len(r) > 0 {
		f.combined++
	}
	if len(w) > 0 {
		f.commands = append(f.commands, w[0])
	}
	if f.err != nil {
		return f.err
	}
	if len(r) > 0 {
		f.reads++
		copy(r, f.reply[:])
	}
	return nil
}

func sht4xFrame(tTicks, hTicks uint16) [6]byte {
	var buf [6]byte
	buf[0], buf[1] = byte(tTicks>>8), byte(tTicks)
	buf[2] = sht4xCRC(buf[0:2])
	buf[3], buf[4] = byte(hTicks>>8), byte(hTicks)
	buf[5] = sht4xCRC(buf[3:5])
	return buf
}

// Sensirion publish 0x92 as the CRC of 0xBEEF; checking against their value
// rather than against this implementation is what makes the frames built
// above trustworthy.
func TestSHT4xCRCMatchesSensirionsCheckValue(t *testing.T) {
	if got := sht4xCRC([]byte{0xBE, 0xEF}); got != 0x92 {
		t.Errorf("CRC(0xBEEF) = %02x, want 92", got)
	}
}

func TestDecodeSHT4x(t *testing.T) {
	// -45 + 175*26214/65535 = 25.0C; -6 + 125*29360/65535 = 50.0%.
	humidity, temperature, err := decodeSHT4x(sht4xFrame(26214, 29360))
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(temperature-25.0) > 0.01 {
		t.Errorf("temperature = %.3fC, want 25.0C", temperature)
	}
	if math.Abs(humidity-50.0) > 0.01 {
		t.Errorf("humidity = %.3f%%, want 50.0%%", humidity)
	}
}

// The transfer function overshoots slightly at both ends, so the raw value is
// clipped rather than reported as -6% or 119%.
func TestDecodeSHT4xClampsHumidity(t *testing.T) {
	if humidity, _, err := decodeSHT4x(sht4xFrame(26214, 0)); err != nil || humidity != 0 {
		t.Errorf("humidity at zero ticks = %.2f, %v; want 0", humidity, err)
	}
	if humidity, _, err := decodeSHT4x(sht4xFrame(26214, 65535)); err != nil || humidity != 100 {
		t.Errorf("humidity at full scale = %.2f, %v; want 100", humidity, err)
	}
}

// A corrupt word must fail loudly. This is the property that makes an I2C part
// safer than a DHT on a marginal bus: there is no plausible wrong answer.
func TestDecodeSHT4xRejectsABadCRC(t *testing.T) {
	frame := sht4xFrame(26214, 29360)
	frame[2] ^= 0xFF
	if _, _, err := decodeSHT4x(frame); err == nil {
		t.Error("a corrupt temperature word was accepted")
	}
	frame = sht4xFrame(26214, 29360)
	frame[5] ^= 0xFF
	if _, _, err := decodeSHT4x(frame); err == nil {
		t.Error("a corrupt humidity word was accepted")
	}
}

// The command and the result must be separate transactions: the sensor is
// still converting and will not answer a repeated start.
func TestSHT4xMeasuresAndReadsSeparately(t *testing.T) {
	bus := &sht4xFake{reply: sht4xFrame(26214, 29360)}
	sensor, err := NewSHT4x(bus)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sensor.ReadRetry(1); err != nil {
		t.Fatal(err)
	}
	if bus.combined != 0 {
		t.Error("command and result were issued as one transaction; the sensor will not have answered")
	}
	if len(bus.commands) != 1 || bus.commands[0] != sht4xMeasureHigh {
		t.Errorf("commands = %#v, want one 0x%02x", bus.commands, sht4xMeasureHigh)
	}
	if bus.reads != 1 {
		t.Errorf("reads = %d, want 1", bus.reads)
	}
}

func TestSHT4xRetriesThenGivesUp(t *testing.T) {
	bus := &sht4xFake{err: errors.New("remote I/O error")}
	sensor, err := NewSHT4x(bus)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sensor.ReadRetry(3); err == nil {
		t.Fatal("a dead bus was reported as a good reading")
	}
	if len(bus.commands) != 3 {
		t.Errorf("tried %d times, want 3", len(bus.commands))
	}
}

func TestSHT4xDescribesItself(t *testing.T) {
	sensor, err := NewSHT4x(&sht4xFake{reply: sht4xFrame(26214, 29360)})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sensor.Describe(), "sht4x on I2C 0x44"; got != want {
		t.Errorf("Describe() = %q, want %q", got, want)
	}
}
