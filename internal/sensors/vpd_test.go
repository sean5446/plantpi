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
