package main

import (
	"math"
	"testing"
	"time"
)

func TestParseSoilConfigDefaults(t *testing.T) {
	configs, err := parseSoilConfig("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(configs) != 4 {
		t.Fatalf("got %d probes, want 4", len(configs))
	}
	for i, config := range configs {
		if config.Name != []string{"soil1", "soil2", "soil3", "soil4"}[i] {
			t.Errorf("probe %d name = %q", i, config.Name)
		}
		if config.Channel != i {
			t.Errorf("probe %d channel = %d, want %d", i, config.Channel, i)
		}
		if config.DryV != 0 || config.WetV != 3 {
			t.Errorf("probe %d calibration = %v..%v, want 0..3", i, config.DryV, config.WetV)
		}
	}
}

func TestParseSoilConfigCustom(t *testing.T) {
	configs, err := parseSoilConfig(
		" Plant A , Plant B ", "0.6,0.55", "2.8,2.9",
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(configs) != 2 {
		t.Fatalf("got %d probes, want 2", len(configs))
	}
	if configs[1].Name != "Plant B" || configs[1].Channel != 1 {
		t.Errorf("second probe = %+v", configs[1])
	}
	if configs[0].DryV != 0.6 || configs[0].WetV != 2.8 {
		t.Errorf("first probe calibration = %+v", configs[0])
	}
}

func TestParseSoilConfigErrors(t *testing.T) {
	cases := []struct {
		name, dry, wet string
	}{
		{"a,b,c", "1,2", "3,4"}, // wrong dry count
		{"a,b", "1,2", "3,4,5"}, // wrong wet count
		{"a,b,c,d,e", "", ""},   // too many probes
		{"a", "1", "1"},         // dry == wet
		{"a", "oops", "3"},      // bad number
	}
	for _, tc := range cases {
		if _, err := parseSoilConfig(tc.name, tc.dry, tc.wet); err == nil {
			t.Errorf("parseSoilConfig(%q, %q, %q) unexpectedly succeeded", tc.name, tc.dry, tc.wet)
		}
	}
}

func TestMoisturePercentCalibration(t *testing.T) {
	cases := []struct {
		voltage, dry, wet, want float64
	}{
		{1.5, 0, 3, 50},    // default linear map
		{0.6, 0.6, 2.8, 0}, // at dry voltage
		{2.8, 0.6, 2.8, 100},
		{1.7, 0.6, 2.8, 50},
		{0.5, 0.6, 2.8, 0}, // clamp below dry
		{3.0, 0.6, 2.8, 100},
		{1.4, 2.8, 0.6, 63.63636363636363}, // probe reads lower when wet
		{1.4, 1.4, 1.4, 0},                 // degenerate config
	}
	for _, tc := range cases {
		got := moisturePercent(tc.voltage, tc.dry, tc.wet)
		if math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("moisturePercent(%v, %v, %v) = %v, want %v", tc.voltage, tc.dry, tc.wet, got, tc.want)
		}
	}
}

func TestStatusFor(t *testing.T) {
	now := time.Now()
	if got := statusFor(true, nil, false); got != statusOK {
		t.Errorf("healthy sensor status = %q", got)
	}
	if got := statusFor(false, &now, false); got != statusWarning {
		t.Errorf("failed with past good reading status = %q", got)
	}
	if got := statusFor(false, nil, false); got != statusDisconnected {
		t.Errorf("never-good sensor status = %q", got)
	}
	// Still settling: not read yet is not the same as not there.
	if got := statusFor(false, nil, true); got != statusConnecting {
		t.Errorf("unread sensor during startup = %q, want %q", got, statusConnecting)
	}
	// A sensor that worked once is a warning even while settling, because the
	// last good reading is still the best thing to show.
	if got := statusFor(false, &now, true); got != statusWarning {
		t.Errorf("previously good sensor during startup = %q", got)
	}
}

// A brand new snapshot has read nothing yet. It used to report every device as
// disconnected, which painted the dashboard red for the first minute of every
// restart; it should say it is still connecting instead.
func TestFreshSnapshotIsConnectingNotDisconnected(t *testing.T) {
	configs, err := parseSoilConfig("Plant A,Plant B", "", "")
	if err != nil {
		t.Fatal(err)
	}
	snap := initialSensorSnapshot(configs)

	if snap.Status != statusConnecting {
		t.Errorf("overall status = %q, want %q", snap.Status, statusConnecting)
	}
	for name, status := range map[string]string{
		"dht": snap.DHTStatus, "veml": snap.VEMLStatus, "as": snap.ASStatus,
	} {
		if status != statusConnecting {
			t.Errorf("%s status = %q, want %q", name, status, statusConnecting)
		}
	}
	for _, probe := range snap.Soil {
		if probe.Status != statusConnecting {
			t.Errorf("probe %q status = %q, want %q", probe.Name, probe.Status, statusConnecting)
		}
	}
	if warnings := buildWarnings(snap, PlugSnapshot{Status: statusOK}, TimerSnapshot{}); len(warnings) != 0 {
		t.Errorf("a settling snapshot should raise no warnings, got %v", warnings)
	}

	// Once the settle window has passed with still no reading, the hardware is
	// genuinely missing and should be reported as such.
	snap.startedAt = time.Now().Add(-2 * sensorSettleWindow)
	finalizeSensorSnapshot(&snap)
	if snap.Status != statusDisconnected {
		t.Errorf("status after the settle window = %q, want %q", snap.Status, statusDisconnected)
	}
	if warnings := buildWarnings(snap, PlugSnapshot{Status: statusOK}, TimerSnapshot{}); len(warnings) == 0 {
		t.Error("a sensor that never arrived should raise warnings")
	}
}

func TestDemoSensorStatuses(t *testing.T) {
	configs, err := parseSoilConfig("Plant A,Plant B,Plant C,Plant D", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sensor := NewSensor(NewDemoSampler(configs, true), configs)
	sensor.SampleNow()
	snap := sensor.Snapshot()

	if len(snap.Soil) != 4 {
		t.Fatalf("got %d soil readings, want 4", len(snap.Soil))
	}
	if snap.Soil[0].Status != statusOK {
		t.Errorf("healthy probe status = %q", snap.Soil[0].Status)
	}
	if snap.Soil[2].Status != statusDisconnected {
		t.Errorf("disconnected probe status = %q", snap.Soil[2].Status)
	}
	if snap.Soil[3].Status != statusWarning {
		t.Errorf("stale probe status = %q", snap.Soil[3].Status)
	}
	if snap.Status != statusWarning {
		t.Errorf("overall status = %q, want warning", snap.Status)
	}
	if !snap.DHTOK || !snap.VEMLOK || !snap.ASOK {
		t.Error("demo should generate healthy DHT/VEML/AS readings")
	}
}

func TestOutsideCalibrationFlagsPeggedProbes(t *testing.T) {
	// A probe wired dry=2.68 V, wet=1.30 V reading 0.92 V is past "wet": the
	// percentage clamps to 100 and the real state is hidden without this flag.
	if !outsideCalibration(0.92, 2.68, 1.30) {
		t.Error("0.92 V should read as outside a 2.68 -> 1.30 V span")
	}
	if !outsideCalibration(2.90, 2.68, 1.30) {
		t.Error("2.90 V should read as outside a 2.68 -> 1.30 V span")
	}
	for _, voltage := range []float64{2.68, 2.00, 1.30} {
		if outsideCalibration(voltage, 2.68, 1.30) {
			t.Errorf("%.2f V is inside the span", voltage)
		}
	}
	// Ordinary noise just past an endpoint is not worth a warning.
	if outsideCalibration(2.70, 2.68, 1.30) {
		t.Error("a reading barely past dry should be tolerated")
	}
	if outsideCalibration(1.0, 1.0, 1.0) {
		t.Error("an uncalibrated probe should not be reported as pegged")
	}
}
