package sensors

import (
	"math"
	"testing"
)

func TestVapourPressureDeficit(t *testing.T) {
	for _, c := range []struct {
		name          string
		tempF, rh     float64
		want, epsilon float64
	}{
		// 20 °C saturates at about 2.339 kPa, so half-dry air is half of that.
		{"20C at 50%", 68, 50, 1.17, 0.02},
		// Saturated air has no deficit whatever the temperature.
		{"saturated", 77, 100, 0, 0.001},
		// The point of the metric: the same humidity is a very different
		// demand on the plant at a higher temperature.
		{"30C at 50%", 86, 50, 2.12, 0.03},
		{"plantpi's own reading", 76.3, 47.2, 1.63, 0.01},
	} {
		got := VapourPressureDeficitKPa(c.tempF, c.rh)
		if math.Abs(got-c.want) > c.epsilon {
			t.Errorf("%s: VPD = %.3f kPa, want %.2f ± %.2f", c.name, got, c.want, c.epsilon)
		}
	}
}

// A humidity reading outside 0..100 is a broken sensor, not a negative
// deficit: clamp rather than return a number that cannot exist.
func TestVapourPressureDeficitClampsImpossibleHumidity(t *testing.T) {
	if got := VapourPressureDeficitKPa(70, 140); got != 0 {
		t.Errorf("VPD at 140%% RH = %v, want 0", got)
	}
	dry := VapourPressureDeficitKPa(70, -5)
	full := VapourPressureDeficitKPa(70, 0)
	if math.Abs(dry-full) > 1e-9 {
		t.Errorf("negative humidity = %v, want it clamped to the 0%% value %v", dry, full)
	}
}

// The bug this pair exists to prevent: 73 F at 35 % RH is 1.80 kPa of air
// VPD, which read against the published (leaf) ranges says "too dry" and is
// wrong. The leaf figure is about 1.48, comfortably inside the band below.
func TestLeafVPDReadsBelowAirVPD(t *testing.T) {
	air := VapourPressureDeficitKPa(73, 35)
	leaf := LeafVapourPressureDeficitKPa(73, 35)
	if math.Abs(air-1.80) > 0.02 {
		t.Errorf("air VPD = %.3f, want about 1.80", air)
	}
	if math.Abs(leaf-1.48) > 0.02 {
		t.Errorf("leaf VPD = %.3f, want about 1.48", leaf)
	}
	if leaf >= air {
		t.Errorf("leaf VPD %.3f is not below air VPD %.3f", leaf, air)
	}
	// The difference is exactly the gap used to redraw the bands.
	if gap := LeafToAirKPa(73); math.Abs((air-leaf)-gap) > 1e-9 {
		t.Errorf("air-leaf = %.4f but LeafToAirKPa says %.4f", air-leaf, gap)
	}
}

// The gap is not a constant, which is why it cannot be a fixed offset baked
// into the band boundaries.
func TestLeafToAirGapGrowsWithTemperature(t *testing.T) {
	cool, warm := LeafToAirKPa(64), LeafToAirKPa(86) // 18 C and 30 C
	if cool < 0.2 || cool > 0.3 {
		t.Errorf("gap at 18 C = %.3f, want about 0.25", cool)
	}
	if warm < 0.4 || warm > 0.5 {
		t.Errorf("gap at 30 C = %.3f, want about 0.46", warm)
	}
	if warm <= cool {
		t.Error("the gap should widen as it gets warmer")
	}
}

func TestLeafVPDIsNeverNegative(t *testing.T) {
	// Air at 100 % RH is already past saturation for a cooler leaf, which
	// is dew forming, not a negative deficit.
	if got := LeafVapourPressureDeficitKPa(75, 100); got != 0 {
		t.Errorf("leaf VPD in saturated air = %v, want 0", got)
	}
}
