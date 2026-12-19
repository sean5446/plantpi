package main

import (
	"math"
	"testing"
)

// The bug: 73 F at 35 % RH is 1.80 kPa of air VPD, and reading that against
// the published leaf ranges called it "Too dry". The leaf figure is 1.48,
// which is the band below -- the plant is on the dry side of comfortable,
// not in stress.
func TestGaugeJudgesByTheLeafNotTheAir(t *testing.T) {
	gauge := newVPDGauge(73, 35)
	if math.Abs(gauge.Reading-1.80) > 0.02 {
		t.Errorf("shows %.2f kPa, want the measured air figure of 1.80", gauge.Reading)
	}
	if math.Abs(gauge.Leaf-1.48) > 0.02 {
		t.Errorf("leaf estimate %.2f, want about 1.48", gauge.Leaf)
	}
	if gauge.Verdict.Label != "Getting dry" {
		t.Errorf("verdict %q, want \"Getting dry\" -- judging air against leaf ranges is the old bug", gauge.Verdict.Label)
	}
}

func TestVPDVerdictPicksTheBand(t *testing.T) {
	for _, c := range []struct {
		leafKPa float64
		want    string
	}{
		{0.0, "Too humid"},
		{0.39, "Too humid"},
		{0.4, "Humid"}, // a boundary belongs to the band it opens
		{0.95, "Ideal"},
		{1.2, "Getting dry"},
		{1.59, "Getting dry"},
		{1.6, "Too dry"},
		{3.4, "Too dry"}, // nothing lies beyond the last band
	} {
		if got := vpdVerdict(c.leafKPa).Label; got != c.want {
			t.Errorf("leaf %.2f kPa: got %q, want %q", c.leafKPa, got, c.want)
		}
	}
}

func TestVPDNeedleStaysOnTheTrack(t *testing.T) {
	for _, c := range []struct{ kPa, want float64 }{
		{-1, 0}, {0, 0}, {1.25, 50}, {2.5, 100}, {9, 100},
	} {
		if got := vpdNeedlePct(c.kPa); got != c.want {
			t.Errorf("%.2f kPa: needle at %.1f%%, want %.1f%%", c.kPa, got, c.want)
		}
	}
}

// Whatever the temperature, the bands must tile the track exactly once: a
// gap or an overlap misplaces every band after it.
func TestVPDZoneWidthsCoverTheTrackAtEveryTemperature(t *testing.T) {
	for _, tempF := range []float64{55, 64, 73, 80, 86, 95} {
		total := 0.0
		for _, zone := range newVPDGauge(tempF, 45).Zones {
			if zone.WidthPct < 0 {
				t.Errorf("%.0f F: zone %s has negative width", tempF, zone.Key)
			}
			total += zone.WidthPct
		}
		if math.Abs(total-100) > 0.01 {
			t.Errorf("%.0f F: widths total %.2f%%, want 100%%", tempF, total)
		}
	}
}

// The bands sit higher when it is warm, because the leaf-to-air gap widens.
func TestBandsShiftWithTemperature(t *testing.T) {
	cool, warm := newVPDGauge(64, 45), newVPDGauge(86, 45)
	if warm.Gap <= cool.Gap {
		t.Errorf("gap at 86 F (%.3f) should exceed that at 64 F (%.3f)", warm.Gap, cool.Gap)
	}
	// So the same air VPD is judged more kindly when the room is warm.
	if warm.Zones[0].WidthPct <= cool.Zones[0].WidthPct {
		t.Error("the humid band should take more of the track at the warmer temperature")
	}
}

func TestVPDGaugeMarksOnlyTheCurrentZone(t *testing.T) {
	on := 0
	for _, zone := range newVPDGauge(73, 55).Zones {
		if zone.Current {
			on++
		}
	}
	if on != 1 {
		t.Errorf("%d zones highlighted, want exactly 1", on)
	}
}
