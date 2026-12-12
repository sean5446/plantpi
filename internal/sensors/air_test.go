package sensors

import (
	"math"
	"strings"
	"testing"
)

// A sensor is selected by the frame it puts on the wire, and the same part is
// sold under several names. Getting this mapping wrong is not a loud failure:
// it produces plausible readings from the wrong decoder.
func TestAirKindAliases(t *testing.T) {
	for _, tc := range []struct{ given, want string }{
		{"am2302", KindAM2302},
		{"AM2302", KindAM2302},
		{"  dht22 ", KindAM2302},
		{"dht11", KindDHT11},
		{"sht4x", KindSHT4x},
		{"SHT41", KindSHT4x},
		{"sht45", KindSHT4x},
	} {
		got, err := NormalizeAirKind(tc.given)
		if err != nil || got != tc.want {
			t.Errorf("NormalizeAirKind(%q) = %q, %v; want %q", tc.given, got, err, tc.want)
		}
	}
}

// The DHT12 is refused on purpose. Its one-wire frame is an integer byte plus
// a decimal byte, which is neither supported format, and decoding it as an
// AM2302 yields numbers that look fine and are wrong.
func TestDHT12IsRefusedWithAReason(t *testing.T) {
	_, err := NormalizeAirKind("dht12")
	if err == nil {
		t.Fatal("dht12 was accepted; it has no verified decoder")
	}
	for _, want := range []string{"integer", "decimal", "am2302"} {
		if !strings.Contains(strings.ToLower(err.Error()), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestUnknownAirSensorIsRejected(t *testing.T) {
	if _, err := NormalizeAirKind("bme280"); err == nil {
		t.Error("an unsupported part should be refused at startup")
	}
}

// An I2C part cannot be built without a bus, and must say so rather than
// failing later on the first read.
func TestI2CAirSensorNeedsABus(t *testing.T) {
	if !AirKindIsI2C(KindSHT4x) || AirKindIsI2C(KindAM2302) {
		t.Fatal("AirKindIsI2C disagrees with the sensor list")
	}
	if _, err := NewAirSensor(KindSHT4x, "GPIO4", nil); err == nil {
		t.Error("sht4x without a bus should fail at construction")
	}
}

// The two one-wire frames are different encodings of the same five bytes.
// These are the readings the dead Pi was actually producing.
func TestDecodeDHTFrames(t *testing.T) {
	// 30.2% and 23.0C as an AM2302 sends them: 302 = 0x012E, 230 = 0x00E6.
	// The checksum is the low byte of the sum: 0x01+0x2E+0x00+0xE6 = 0x115.
	am := [5]uint8{0x01, 0x2E, 0x00, 0xE6, 0x15}
	humidity, temperature, err := decodeDHT(am, KindAM2302)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(humidity-30.2) > 0.001 || math.Abs(temperature-23.0) > 0.001 {
		t.Errorf("AM2302 decoded as %.1f%% / %.1fC, want 30.2%% / 23.0C", humidity, temperature)
	}

	// The same bytes read as a DHT11 give whole units, and the integer
	// bytes of an AM2302 frame are not the reading -- which is exactly why
	// the two must not be confused.
	humidity, temperature, err = decodeDHT(am, KindDHT11)
	if err != nil {
		t.Fatal(err)
	}
	if humidity != 1 || temperature != 0 {
		t.Errorf("DHT11 decode = %.0f%% / %.0fC, want the raw integer bytes", humidity, temperature)
	}
}

// Below freezing, the AM2302 sets the top bit of the temperature word rather
// than using two's complement.
func TestDecodeAM2302NegativeTemperature(t *testing.T) {
	// -10.5C -> 105 with the sign bit: 0x8069.
	// 0x01+0x2C+0x80+0x69 = 0x116, so the checksum byte is 0x16.
	frame := [5]uint8{0x01, 0x2C, 0x80, 0x69, 0x16}
	_, temperature, err := decodeDHT(frame, KindAM2302)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(temperature-(-10.5)) > 0.001 {
		t.Errorf("temperature = %.1fC, want -10.5C", temperature)
	}
}

func TestDecodeDHTRejectsABadChecksum(t *testing.T) {
	frame := [5]uint8{0x01, 0x2E, 0x00, 0xE6, 0x00}
	if _, _, err := decodeDHT(frame, KindAM2302); err == nil {
		t.Error("a corrupt frame was accepted")
	}
}

// The checksum is the low byte of the sum, so a frame whose bytes add past 255
// must still verify. This is the case a naive wider-integer sum gets wrong.
func TestDecodeDHTChecksumWrapsAtAByte(t *testing.T) {
	// 55.4% / 25.1C: 554 = 0x022A, 251 = 0x00FB. Sum = 0x0227, low byte 0x27.
	frame := [5]uint8{0x02, 0x2A, 0x00, 0xFB, 0x27}
	humidity, temperature, err := decodeDHT(frame, KindAM2302)
	if err != nil {
		t.Fatalf("a valid wrapped checksum was rejected: %v", err)
	}
	if math.Abs(humidity-55.4) > 0.001 || math.Abs(temperature-25.1) > 0.001 {
		t.Errorf("decoded %.1f%% / %.1fC, want 55.4%% / 25.1C", humidity, temperature)
	}
}

// The range check is the backstop against decoding a frame with the wrong
// format: a real DHT12 frame read as an AM2302 lands far outside it, which is
// what should have caught the mislabel in the first place.
func TestDecodeDHTRejectsOutOfRange(t *testing.T) {
	// A DHT12 reporting 30.2%: integer 30, decimal 2. As an AM2302 that
	// reads as 768.2%.
	frame := [5]uint8{30, 2, 23, 0, 30 + 2 + 23 + 0}
	if _, _, err := decodeDHT(frame, KindAM2302); err == nil {
		t.Error("a DHT12 frame decoded as an AM2302 was accepted as 768% humidity")
	}
}
