package main

import (
	"testing"
	"time"
)

// The bug this guards: during bring-up the air sensor had not answered yet,
// and two readings were stored as 0 °F / 0 %. Those are plausible-looking
// numbers, so they became the day's minimum and dragged the average down,
// rather than showing up as the missing data they were.
func TestPersistReadingOmitsSensorsThatNeverRead(t *testing.T) {
	soil := []SoilConfig{{Name: "A0", Channel: 0, DryV: 2.693, WetV: 1.004}}
	snap := initialSensorSnapshot(soil)

	reading := persistReading(snap, PlugSnapshot{})

	if reading.TemperatureF != nil {
		t.Errorf("temperature stored as %v before the sensor ever read", *reading.TemperatureF)
	}
	if reading.HumidityPct != nil {
		t.Errorf("humidity stored as %v before the sensor ever read", *reading.HumidityPct)
	}
	if reading.Lux != nil {
		t.Errorf("lux stored as %v before the sensor ever read", *reading.Lux)
	}
	if reading.WhiteCount != nil {
		t.Errorf("white count stored as %v before the sensor ever read", *reading.WhiteCount)
	}
}

func TestPersistReadingKeepsValuesOnceTheSensorHasAnswered(t *testing.T) {
	soil := []SoilConfig{{Name: "A0", Channel: 0, DryV: 2.693, WetV: 1.004}}
	snap := initialSensorSnapshot(soil)
	snap.TemperatureF, snap.HumidityPct = 71.8, 42.5
	snap.Lux, snap.WhiteCount = 900, 700
	now := time.Now()
	markOK(&snap.DHTOK, &snap.DHTError, &snap.dhtLastGood, now)
	markOK(&snap.VEMLOK, &snap.VEMLError, &snap.vemlLastGood, now)

	reading := persistReading(snap, PlugSnapshot{})

	if reading.TemperatureF == nil || *reading.TemperatureF != 71.8 {
		t.Errorf("temperature = %v, want 71.8", reading.TemperatureF)
	}
	if reading.Lux == nil || *reading.Lux != 900 {
		t.Errorf("lux = %v, want 900", reading.Lux)
	}
}

// A sensor that answered once and then failed still has something true to
// report: the last value it gave. Only the never-read case is a gap.
func TestPersistReadingKeepsTheLastGoodValueAfterAFailedRead(t *testing.T) {
	soil := []SoilConfig{{Name: "A0", Channel: 0, DryV: 2.693, WetV: 1.004}}
	snap := initialSensorSnapshot(soil)
	snap.TemperatureF = 71.8
	markOK(&snap.DHTOK, &snap.DHTError, &snap.dhtLastGood, time.Now())
	markErr(&snap.DHTOK, &snap.DHTError, "checksum 8a != ca")

	reading := persistReading(snap, PlugSnapshot{})

	if reading.TemperatureF == nil || *reading.TemperatureF != 71.8 {
		t.Errorf("a transient failure discarded the last good value: %v", reading.TemperatureF)
	}
}
