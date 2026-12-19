package main

import (
	"testing"
	"time"
)

// A sensor that has never answered leaves zeros in the snapshot, and 0 F at
// 0 % RH is a perfectly computable 0.15 kPa -- a number with no reading
// behind it, which /status would publish to anything scraping it.
func TestVPDIsAbsentUntilTheAirSensorHasRead(t *testing.T) {
	var snap SensorSnapshot
	finalizeSensorSnapshot(&snap)
	if snap.VPDkPa != 0 {
		t.Errorf("VPD = %v before any reading, want 0", snap.VPDkPa)
	}

	read := time.Now()
	snap = SensorSnapshot{TemperatureF: 76.3, HumidityPct: 47.2, DHTOK: true, dhtLastGood: &read}
	finalizeSensorSnapshot(&snap)
	if snap.VPDkPa < 1.6 || snap.VPDkPa > 1.7 {
		t.Errorf("VPD = %.3f after a good reading, want about 1.63", snap.VPDkPa)
	}
}
