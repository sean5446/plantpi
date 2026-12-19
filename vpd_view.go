package main

import "fmt"

// vpdScaleMax is the top of the gauge, in kPa. It matches the VPD history
// axis so the two read the same, and 2.0 is past the point where any
// houseplant is already unhappy -- there is nothing above it worth drawing.
const vpdScaleMax = 2.0

// vpdZone is one band of the comfort scale.
type vpdZone struct {
	UpTo    float64 // kPa; the last zone carries vpdScaleMax
	Key     string  // CSS class
	Label   string
	Meaning string
}

// vpdZones are the ranges quoted in greenhouse horticulture, which assume a
// foliage plant in vegetative growth -- which is what sits under this lamp.
//
// Treat the boundaries as soft. The published figures are leaf VPD, and this
// gauge plots air VPD, which runs a little higher because a leaf under a lamp
// is a degree or two cooler than the air around it. A reading just over a
// line is not a different regime, and a plant in flower or a tray of
// cuttings wants a different band entirely.
var vpdZones = []vpdZone{
	{0.4, "wet", "Too humid", "Transpiration nearly stops, so the plant stops drawing nutrients up with it. Fungus and mould weather."},
	{0.8, "humid", "Humid", "Gentle. Where you want cuttings and seedlings, a little damp for an established plant."},
	{1.2, "ideal", "Ideal", "The band most foliage houseplants grow best in."},
	{1.6, "dry", "Getting dry", "Still fine for a flowering plant, thirsty work for a leafy one. Expect to water more often."},
	{vpdScaleMax, "arid", "Too dry", "The plant closes its stomata to save water, and growth stalls while it does. Wilting follows."},
}

// vpdVerdict is the zone a reading falls in. Anything above the scale is
// still the top zone: there is no band beyond "too dry".
func vpdVerdict(kPa float64) vpdZone {
	for _, zone := range vpdZones {
		if kPa < zone.UpTo {
			return zone
		}
	}
	return vpdZones[len(vpdZones)-1]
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

// vpdZoneWidthPct is how much of the track one zone occupies, so the bands
// are drawn to scale rather than as five equal blocks.
func vpdZoneWidthPct(i int) float64 {
	from := 0.0
	if i > 0 {
		from = vpdZones[i-1].UpTo
	}
	return (vpdZones[i].UpTo - from) / vpdScaleMax * 100
}

// vpdGauge is everything the template needs to draw the scale.
type vpdGauge struct {
	Zones    []vpdZoneView
	Verdict  vpdZone
	NeedlePc float64
	Reading  float64
}

type vpdZoneView struct {
	vpdZone
	WidthPct float64
	Current  bool
}

func newVPDGauge(kPa float64) vpdGauge {
	verdict := vpdVerdict(kPa)
	zones := make([]vpdZoneView, len(vpdZones))
	for i, zone := range vpdZones {
		zones[i] = vpdZoneView{vpdZone: zone, WidthPct: vpdZoneWidthPct(i), Current: zone.Key == verdict.Key}
	}
	return vpdGauge{Zones: zones, Verdict: verdict, NeedlePc: vpdNeedlePct(kPa), Reading: kPa}
}

// Tip is the hover text: what the reading means, and the band it sits in.
func (g vpdGauge) Tip() string {
	return fmt.Sprintf("%.2f kPa — %s. %s Ranges are for foliage plants in vegetative growth; cuttings prefer the humid band and flowering plants tolerate the dry one. Measured at air temperature, so it reads a little above the leaf VPD that growing guides quote.",
		g.Reading, g.Verdict.Label, g.Verdict.Meaning)
}
