package main

import "testing"

func TestVPDVerdictPicksTheBand(t *testing.T) {
	for _, c := range []struct {
		kPa  float64
		want string
	}{
		{0.0, "Too humid"},
		{0.39, "Too humid"},
		{0.4, "Humid"}, // a boundary belongs to the band it opens
		{0.95, "Ideal"},
		{1.2, "Getting dry"},
		{1.59, "Getting dry"},
		{1.6, "Too dry"},
		{3.4, "Too dry"}, // nothing lies beyond the end of the scale
	} {
		if got := vpdVerdict(c.kPa).Label; got != c.want {
			t.Errorf("%.2f kPa: got %q, want %q", c.kPa, got, c.want)
		}
	}
}

// A reading past either end pins to that end: the marker must stay on the
// track even when the air is drier than the gauge can draw.
func TestVPDNeedleStaysOnTheTrack(t *testing.T) {
	for _, c := range []struct{ kPa, want float64 }{
		{-1, 0}, {0, 0}, {1, 50}, {2, 100}, {9, 100},
	} {
		if got := vpdNeedlePct(c.kPa); got != c.want {
			t.Errorf("%.2f kPa: needle at %.1f%%, want %.1f%%", c.kPa, got, c.want)
		}
	}
}

// The bands are drawn to scale, so the widths must cover the track exactly
// once -- a gap or an overlap would misplace every band after it.
func TestVPDZoneWidthsCoverTheTrack(t *testing.T) {
	total := 0.0
	for i := range vpdZones {
		width := vpdZoneWidthPct(i)
		if width <= 0 {
			t.Errorf("zone %d (%s) has width %.1f%%", i, vpdZones[i].Key, width)
		}
		total += width
	}
	if total < 99.99 || total > 100.01 {
		t.Errorf("zone widths total %.2f%%, want 100%%", total)
	}
}

func TestVPDGaugeMarksOnlyTheCurrentZone(t *testing.T) {
	gauge := newVPDGauge(1.0)
	on := 0
	for _, zone := range gauge.Zones {
		if zone.Current {
			on++
			if zone.Key != "ideal" {
				t.Errorf("1.0 kPa highlighted %q, want ideal", zone.Key)
			}
		}
	}
	if on != 1 {
		t.Errorf("%d zones highlighted, want exactly 1", on)
	}
}
