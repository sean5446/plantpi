package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"plantpi/internal/store"
)

type historyLink struct {
	Key   string
	Label string
}

type historyRange struct {
	Key   string
	Label string
	Dur   time.Duration
	Step  time.Duration
}

// historyRanges control both the query window and the payload size. Buckets
// keep a year under a few hundred points instead of tens of thousands.
var historyRanges = []historyRange{
	{"24h", "24 hours", 24 * time.Hour, time.Minute},
	{"7d", "7 days", 7 * 24 * time.Hour, time.Hour},
	{"30d", "30 days", 30 * 24 * time.Hour, time.Hour},
	{"90d", "90 days", 90 * 24 * time.Hour, 6 * time.Hour},
	{"1y", "1 year", 365 * 24 * time.Hour, 24 * time.Hour},
}

var historyViews = []historyLink{
	{"climate", "Climate"},
	{"vpd", "VPD"},
	{"light", "Light"},
	{"spectrum", "Spectrum"},
	{"moisture", "Moisture"},
	{"grow-light", "Grow light"},
}

var seriesColors = []string{
	"#1565c0", "#2e7d32", "#ef6c00", "#6a1b9a", "#00838f", "#c62828", "#4e342e",
}

type historySeries struct {
	Metric   string
	Band     *spectralBand
	Label    string
	Unit     string
	Color    string
	Axis     string
	Step     bool
	OnOff    bool
	Decimals int
	// SuggestedMin and SuggestedMax frame the axis this series is read
	// against. Both are optional, and both are suggestions: see axisFraming.
	SuggestedMin *float64
	SuggestedMax *float64
}

type historyPageView struct {
	Active     string
	Now        string
	View       string
	Title      string
	Range      string
	RangeLabel string
	Views      []historyLink
	Ranges     []historyLink
	Stats      []seriesStats
	ChartJSON  template.JS
	HasData    bool
	Error      string
	Events     []eventView
	EventLimit int
	Message    string
}

// eventView is one row of the list under the chart.
type eventView struct {
	N    int
	ID   int64
	When string
	Note string
}

type seriesStats struct {
	Label  string
	Color  string
	Latest string
	Min    string
	Max    string
	Avg    string
}

type chartSeries struct {
	Label    string     `json:"label"`
	Unit     string     `json:"unit"`
	Color    string     `json:"color"`
	Axis     string     `json:"axis,omitempty"`
	Step     bool       `json:"step,omitempty"`
	OnOff    bool       `json:"onoff,omitempty"`
	Decimals int        `json:"decimals"`
	Data     []*float64 `json:"data"`
}

type chartPayload struct {
	Labels []int64       `json:"labels"`
	Series []chartSeries `json:"series"`
	Range  string        `json:"range"`
	YUnit  string        `json:"y_unit,omitempty"`
	Y1Unit string        `json:"y1_unit,omitempty"`
	YOnOff bool          `json:"y_onoff,omitempty"`
	YMin   *float64      `json:"y_min,omitempty"`
	YMax   *float64      `json:"y_max,omitempty"`
	Y1Min  *float64      `json:"y1_min,omitempty"`
	Y1Max  *float64      `json:"y1_max,omitempty"`
	Events []chartEvent  `json:"events,omitempty"`
}

// chartEvent is one marker on the time axis: something you did to the plant.
// The chart draws a numbered line and the page lists the notes beneath it,
// which stays readable on a phone where a label per line would not.
type chartEvent struct {
	N    int    `json:"n"`
	At   int64  `json:"at"` // ms, matching the chart's labels
	Note string `json:"note"`
}

// axisFraming is the range a metric should be read against, independent of the
// readings that happen to be on screen.
//
// An axis fitted to its data makes a still room look like a storm: three
// degrees of overnight drift fills the whole plot, and a glance reads it as a
// crisis. Framing each metric against a range it is meaningfully measured in
// restores the sense of scale that autoscaling throws away.
//
// How a metric is framed depends on whether its zero means anything. Zero
// Fahrenheit is an arbitrary point on an arbitrary scale and no plant cares
// about it, so temperature gets a window either side of room temperature
// instead. Percentages, lux and raw counts are ratio quantities whose zero is
// a real value -- no light, no water -- so they are anchored there, and a
// light chart that silently starts at 400 lux no longer hides how much light
// is actually falling on the plant.
//
// These are suggestions rather than limits. Chart.js widens an axis whose data
// runs past them, so a genuine heatwave or a dead probe is still drawn in
// full. Nothing here can clip a reading out of view.
var (
	tempMin, tempMax       = framing(60, 90) // °F, the comfortable indoor span
	percentMin, percentMax = framing(0, 100) // humidity and soil, the full domain
	countMin, countMax     = floorAt(0)      // lux, white, spectral counts
	vpdMin, vpdMax         = framing(0, 2)   // kPa, zero to about as dry as a room gets
)

// framing and floorAt build the optional bounds above. A nil bound means "no
// opinion", which is why these are pointers: an anchor at zero has to be
// distinguishable from no anchor at all. floorAt leaves the top open, for
// quantities like lux that have no natural ceiling to draw.
func framing(min, max float64) (*float64, *float64) { return &min, &max }

func floorAt(min float64) (*float64, *float64) { return &min, nil }

func metricView(metric string) string {
	switch {
	case metric == "temp", metric == "humidity":
		return "climate"
	case metric == "vpd":
		return "vpd"
	case metric == "lux", metric == "white":
		return "light"
	case metric == "light":
		return "grow-light"
	case strings.HasPrefix(metric, "spectrum:"):
		return "spectrum"
	case strings.HasPrefix(metric, "soil:"):
		return "moisture"
	}
	return "climate"
}

func viewLabel(key string) (string, bool) {
	for _, view := range historyViews {
		if view.Key == key {
			return view.Label, true
		}
	}
	return "", false
}

func rangeByKey(key string) (historyRange, bool) {
	for _, rng := range historyRanges {
		if rng.Key == key {
			return rng, true
		}
	}
	return historyRange{}, false
}

func rangeLinks() []historyLink {
	links := make([]historyLink, len(historyRanges))
	for i, rng := range historyRanges {
		links[i] = historyLink{Key: rng.Key, Label: rng.Label}
	}
	return links
}

func (s *Server) historyPage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	viewKey := query.Get("view")
	if viewKey == "" {
		viewKey = metricView(query.Get("metric"))
	}
	title, ok := viewLabel(viewKey)
	if !ok {
		viewKey, title = "climate", "Climate"
	}
	rng, ok := rangeByKey(query.Get("range"))
	if !ok {
		rng = historyRanges[0]
	}

	view := historyPageView{
		Active:     "history",
		EventLimit: store.EventNoteLimit,
		Message:    eventMessage(query.Get("event")),
		Now:        time.Now().Format("2006-01-02 15:04:05 MST"),
		View:       viewKey,
		Title:      title,
		Range:      rng.Key,
		RangeLabel: rng.Label,
		Views:      historyViews,
		Ranges:     rangeLinks(),
	}

	defs, err := s.historySeries(viewKey)
	if err != nil {
		view.Error = err.Error()
	} else {
		payload, stats, hasData, err := s.historyChart(defs, rng)
		if err != nil {
			view.Error = err.Error()
		} else {
			view.Stats = stats
			view.HasData = hasData
			// Events are the same for every view and range: markers on the
			// time axis, not a series, so they are attached after the
			// chart is built rather than queried alongside the readings.
			payload.Events, view.Events = s.historyEvents(rng)
			raw, err := json.Marshal(payload)
			if err != nil {
				view.Error = err.Error()
			} else {
				view.ChartJSON = template.JS(raw)
			}
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "history.html", view); err != nil {
		log.Printf("rendering history: %v", err)
	}
}

// historyEvents loads the notes falling inside the window, numbered so the
// marker on the chart and the row beneath it refer to each other.
func (s *Server) historyEvents(rng historyRange) ([]chartEvent, []eventView) {
	if s.history == nil {
		return nil, nil
	}
	now := time.Now()
	events, err := s.history.Events(now.Add(-rng.Dur), now)
	if err != nil {
		log.Printf("history: loading events: %v", err)
		return nil, nil
	}
	marks := make([]chartEvent, 0, len(events))
	rows := make([]eventView, 0, len(events))
	for i, event := range events {
		n := i + 1
		marks = append(marks, chartEvent{N: n, At: event.Time.UnixMilli(), Note: event.Note})
		rows = append(rows, eventView{N: n, ID: event.ID, When: event.Time.Format("2006-01-02 15:04"), Note: event.Note})
	}
	return marks, rows
}

func eventMessage(key string) string {
	switch key {
	case "added":
		return "Event added."
	case "deleted":
		return "Event removed."
	case "empty":
		return "An event needs a note."
	case "badtime":
		return "That date and time could not be read."
	}
	return ""
}

func (s *Server) historySeries(view string) ([]historySeries, error) {
	switch view {
	case "climate":
		return []historySeries{
			{Metric: "temp", Label: "Temperature", Unit: "°F", Color: "#e65100", Axis: "y", Decimals: 1,
				SuggestedMin: tempMin, SuggestedMax: tempMax},
			{Metric: "humidity", Label: "Humidity", Unit: "%", Color: "#1565c0", Axis: "y1", Decimals: 1,
				SuggestedMin: percentMin, SuggestedMax: percentMax},
		}, nil
	case "vpd":
		// On its own, not beside temperature and humidity: a deficit of
		// 1.1 kPa and a humidity of 47 % share no scale, and a third axis
		// on a phone-width chart costs more than it explains.
		return []historySeries{
			{Metric: "vpd", Label: "Vapour pressure deficit", Unit: "kPa", Color: "#00796b", Axis: "y", Decimals: 2,
				SuggestedMin: vpdMin, SuggestedMax: vpdMax},
		}, nil
	case "light":
		return []historySeries{
			{Metric: "lux", Label: "Lux (human-weighted)", Unit: "lux", Color: "#f9a825", Axis: "y", Decimals: 0,
				SuggestedMin: countMin, SuggestedMax: countMax},
			{Metric: "white", Label: "White (broadband)", Unit: "counts", Color: "#546e7a", Axis: "y1", Decimals: 0,
				SuggestedMin: countMin, SuggestedMax: countMax},
		}, nil
	case "spectrum":
		defs := make([]historySeries, 0, len(spectralBands))
		for i := range spectralBands {
			band := spectralBands[i]
			defs = append(defs, historySeries{
				Band: &band, Label: band.Label, Unit: "counts",
				Color: band.Color, Axis: "y", Decimals: 0,
				SuggestedMin: countMin, SuggestedMax: countMax,
			})
		}
		return defs, nil
	case "moisture":
		var probes []SoilSnapshot
		if s.sensor != nil {
			probes = s.sensor.Snapshot().Soil
		}
		defs := make([]historySeries, 0, len(probes))
		for i, probe := range probes {
			defs = append(defs, historySeries{
				Metric: "soil:#" + strconv.Itoa(probe.Channel), Label: probe.Name, Unit: "%",
				Color: seriesColors[i%len(seriesColors)], Axis: "y", Decimals: 1,
				SuggestedMin: percentMin, SuggestedMax: percentMax,
			})
		}
		return defs, nil
	case "grow-light":
		return []historySeries{
			{Metric: "light", Label: "Grow light", Color: "#2e7d32", Axis: "y", Step: true, OnOff: true},
		}, nil
	}
	return nil, fmt.Errorf("unknown view %q", view)
}

func (s *Server) historyChart(defs []historySeries, rng historyRange) (chartPayload, []seriesStats, bool, error) {
	now := time.Now()
	since := now.Add(-rng.Dur)
	stepSec := int64(rng.Step / time.Second)
	if stepSec < 1 {
		stepSec = 1
	}
	start := since.Unix()
	start -= start % stepSec
	buckets := int((now.Unix()-start)/stepSec) + 1
	if buckets < 1 {
		buckets = 1
	}

	payload := chartPayload{Range: rng.Key}
	payload.Labels = make([]int64, buckets)
	for i := range payload.Labels {
		payload.Labels[i] = (start + int64(i)*stepSec) * 1000
	}

	metrics := make([]string, 0, len(defs)*4)
	for _, def := range defs {
		if def.Band != nil {
			metrics = append(metrics, def.Band.metrics()...)
		} else if def.Metric != "" {
			metrics = append(metrics, def.Metric)
		}
	}
	points := map[string][]store.Point{}
	if len(metrics) > 0 {
		var err error
		points, err = s.history.SeriesBatch(metrics, since)
		if err != nil {
			return chartPayload{}, nil, false, err
		}
	}

	stats := make([]seriesStats, 0, len(defs))
	hasData := false
	for _, def := range defs {
		var data []*float64
		rawPoints := points[def.Metric]
		if def.Band != nil {
			rawPoints = bandPoints(points, *def.Band)
		}
		if def.OnOff {
			data = bucketPointsLast(rawPoints, start, stepSec, buckets)
		} else {
			data = bucketPoints(rawPoints, start, stepSec, buckets)
		}
		for _, value := range data {
			if value != nil {
				hasData = true
				break
			}
		}
		payload.Series = append(payload.Series, chartSeries{
			Label: def.Label, Unit: def.Unit, Color: def.Color, Axis: def.Axis,
			Step: def.Step, OnOff: def.OnOff, Decimals: def.Decimals, Data: data,
		})
		stats = append(stats, buildStats(def, rawPoints, data))
	}

	payload.YUnit = axisUnit(defs, "y")
	payload.Y1Unit = axisUnit(defs, "y1")
	payload.YMin, payload.YMax = axisFraming(defs, "y")
	payload.Y1Min, payload.Y1Max = axisFraming(defs, "y1")
	for _, def := range defs {
		if def.OnOff {
			payload.YOnOff = true
		}
	}
	return payload, stats, hasData, nil
}

// axisFraming folds the hints of every series sharing an axis into one pair.
// Series on one axis share a unit, so in practice their hints already agree;
// taking the widest pair is simply the combination that cannot crop a series
// the others did not expect.
func axisFraming(defs []historySeries, axis string) (*float64, *float64) {
	var min, max *float64
	for _, def := range defs {
		if def.Axis != axis {
			continue
		}
		if def.SuggestedMin != nil && (min == nil || *def.SuggestedMin < *min) {
			min = def.SuggestedMin
		}
		if def.SuggestedMax != nil && (max == nil || *def.SuggestedMax > *max) {
			max = def.SuggestedMax
		}
	}
	return min, max
}

func axisUnit(defs []historySeries, axis string) string {
	for _, def := range defs {
		if def.Axis == axis {
			return def.Unit
		}
	}
	return ""
}

// bucketPoints aligns points onto a fixed time grid. Empty buckets stay nil so
// the chart breaks the line when a sensor was offline instead of drawing
// through the gap.
func bucketPoints(points []store.Point, start, stepSec int64, buckets int) []*float64 {
	sums := make([]float64, buckets)
	counts := make([]int, buckets)
	for _, point := range points {
		index := int((point.Time.Unix() - start) / stepSec)
		if index < 0 || index >= buckets {
			continue
		}
		sums[index] += point.Value
		counts[index]++
	}
	out := make([]*float64, buckets)
	for i := range out {
		if counts[i] > 0 {
			value := sums[i] / float64(counts[i])
			out[i] = &value
		}
	}
	return out
}

// bucketPointsLast keeps a bucket's final value. It is used for the grow light
// so each bucket has an unambiguous on/off state that matches the "latest"
// summary instead of a fractional average.
func bucketPointsLast(points []store.Point, start, stepSec int64, buckets int) []*float64 {
	values := make([]float64, buckets)
	seen := make([]bool, buckets)
	for _, point := range points {
		index := int((point.Time.Unix() - start) / stepSec)
		if index < 0 || index >= buckets {
			continue
		}
		values[index] = point.Value
		seen[index] = true
	}
	out := make([]*float64, buckets)
	for i := range out {
		if seen[i] {
			value := values[i]
			out[i] = &value
		}
	}
	return out
}

// bandPoints collapses a band's channels into one series: each stored reading
// contributes the sum of that band's channels at that moment. The result is an
// ordinary point series, so bands bucket and summarize exactly like every other
// metric instead of having their own path.
func bandPoints(points map[string][]store.Point, band spectralBand) []store.Point {
	sums := map[int64]float64{}
	for _, name := range band.Channels {
		for _, point := range points["spectrum:"+name] {
			sums[point.Time.Unix()] += point.Value
		}
	}
	if len(sums) == 0 {
		return nil
	}
	out := make([]store.Point, 0, len(sums))
	for unix, value := range sums {
		out = append(out, store.Point{Time: time.Unix(unix, 0), Value: value})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

// buildStats summarizes one series. Latest, min and max come from the stored
// readings so they are true extremes, while avg comes from the bucketed grid so
// it is time-weighted and not skewed by stretches that were sampled more often
// (raw rows for the last day, hourly rollups before that). Every view uses this
// one definition, so a column means the same thing on every chart.
func buildStats(def historySeries, points []store.Point, buckets []*float64) seriesStats {
	stats := seriesStats{Label: def.Label, Color: def.Color}

	var bucketed []float64
	for _, value := range buckets {
		if value != nil {
			bucketed = append(bucketed, *value)
		}
	}
	if len(points) == 0 || len(bucketed) == 0 {
		stats.Latest, stats.Min, stats.Max, stats.Avg = "\u2014", "\u2014", "\u2014", "\u2014"
		return stats
	}

	lo, hi := points[0].Value, points[0].Value
	for _, point := range points {
		if point.Value < lo {
			lo = point.Value
		}
		if point.Value > hi {
			hi = point.Value
		}
	}
	stats.Latest = formatStat(points[len(points)-1].Value, def)
	stats.Min = formatStat(lo, def)
	stats.Max = formatStat(hi, def)

	if def.OnOff {
		var on float64
		for _, point := range points {
			on += point.Value
		}
		stats.Avg = fmt.Sprintf("%.0f%% on", on/float64(len(points))*100)
		return stats
	}

	var sum float64
	for _, value := range bucketed {
		sum += value
	}
	stats.Avg = formatStat(sum/float64(len(bucketed)), def)
	return stats
}

func formatStat(value float64, def historySeries) string {
	if def.OnOff {
		if value >= 0.5 {
			return "On"
		}
		return "Off"
	}
	number := strconv.FormatFloat(value, 'f', def.Decimals, 64)
	switch def.Unit {
	case "":
		return number
	case "%":
		return number + "%"
	default:
		return number + " " + def.Unit
	}
}
