package main

import (
	"fmt"

	"plantpi/internal/sensors"
)

// vpdScaleMax is the top of the gauge, in kPa of air VPD. It has to clear
// the "too dry" boundary once that has been shifted onto the air scale,
// which at 30 C sits near 2.1, and nothing above it is worth drawing.
const vpdScaleMax = 2.5

// vpdZone is one band of the comfort scale. UpTo is quoted in *leaf* VPD,
// because that is the quantity every published growing range uses. It is
// converted to the air scale before being drawn.
type vpdZone struct {
	UpTo    float64
	Key     string
	Label   string
	Meaning string
}

// vpdZones are the ranges quoted in greenhouse horticulture, for a foliage
// plant in vegetative growth -- which is what sits under this lamp. They are
// leaf-VPD figures, and the gauge draws air VPD, so each boundary is moved
// up by the leaf-to-air gap at the current temperature before use. Reading
// an air figure straight off a leaf scale overstates the dryness by a
// quarter to half a kPa, which is a whole band.
var vpdZones = []vpdZone{
	{0.4, "wet", "Too humid", "Transpiration nearly stops, so the plant stops drawing nutrients up with it. Fungus and mould weather."},
	{0.8, "humid", "Humid", "Gentle. Where you want cuttings and seedlings, a little damp for an established plant."},
	{1.2, "ideal", "Ideal", "The band most foliage houseplants grow best in."},
	{1.6, "dry", "Getting dry", "Still fine for a flowering plant, thirsty work for a leafy one. Expect to water more often."},
	{99, "arid", "Too dry", "The plant closes its stomata to save water, and growth stalls while it does. Wilting follows."},
}

// vpdVerdict is the zone a *leaf* VPD falls in.
func vpdVerdict(leafKPa float64) vpdZone {
	for _, zone := range vpdZones {
		if leafKPa < zone.UpTo {
			return zone
		}
	}
	return vpdZones[len(vpdZones)-1]
}

// vpdGauge is everything the template needs to draw the scale.
type vpdGauge struct {
	Zones    []vpdZoneView
	Verdict  vpdZone
	NeedlePc float64
	Reading  float64 // air VPD, the measured figure
	Leaf     float64 // leaf VPD, the estimate the verdict comes from
	Gap      float64
}

type vpdZoneView struct {
	vpdZone
	WidthPct float64
	Current  bool
}

func newVPDGauge(temperatureF, humidityPct float64) vpdGauge {
	air := sensors.VapourPressureDeficitKPa(temperatureF, humidityPct)
	leaf := sensors.LeafVapourPressureDeficitKPa(temperatureF, humidityPct)
	gap := sensors.LeafToAirKPa(temperatureF)
	verdict := vpdVerdict(leaf)

	// Each boundary is a leaf figure plus the gap, which puts it where it
	// belongs on an air-VPD track. The bands therefore shift slightly as
	// the room warms, which is correct: the same air VPD is less demanding
	// on a leaf when the air is cool.
	zones := make([]vpdZoneView, len(vpdZones))
	from := 0.0
	for i, zone := range vpdZones {
		to := zone.UpTo + gap
		if i == len(vpdZones)-1 || to > vpdScaleMax {
			to = vpdScaleMax
		}
		if to < from {
			to = from
		}
		zones[i] = vpdZoneView{
			vpdZone:  zone,
			WidthPct: (to - from) / vpdScaleMax * 100,
			Current:  zone.Key == verdict.Key,
		}
		from = to
	}

	return vpdGauge{
		Zones:    zones,
		Verdict:  verdict,
		NeedlePc: vpdNeedlePct(air),
		Reading:  air,
		Leaf:     leaf,
		Gap:      gap,
	}
}

// vpdNeedlePct places the marker along the gauge, as a percentage. A reading
// past either end pins to that end rather than escaping the track.
func vpdNeedlePct(kPa float64) float64 {
	pct := kPa / vpdScaleMax * 100
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// Tip is the hover text. It names both figures, because the number on the
// card is the measured one and the verdict comes from the estimate.
func (g vpdGauge) Tip() string {
	return fmt.Sprintf(
		"%.2f kPa measured at air temperature. At the leaf, which transpiration holds about %.0f °C cooler, that is roughly %.2f kPa — %s. %s "+
			"Published ranges are leaf figures, so the bands are shifted by the %.2f kPa gap between the two at this temperature; comparing an air reading straight against them overstates the dryness. "+
			"The ranges assume foliage in vegetative growth: cuttings prefer the humid band, flowering plants tolerate the dry one.",
		g.Reading, sensors.LeafOffsetC, g.Leaf, g.Verdict.Label, g.Verdict.Meaning, g.Gap)
}
