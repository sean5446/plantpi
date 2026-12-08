package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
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
	{"7d", "Week", 7 * 24 * time.Hour, time.Hour},
	{"30d", "Month", 30 * 24 * time.Hour, time.Hour},
	{"90d", "3 months", 90 * 24 * time.Hour, 6 * time.Hour},
	{"1y", "Year", 365 * 24 * time.Hour, 24 * time.Hour},
}

var historyViews = []historyLink{
	{"climate", "Climate"},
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
}

func metricView(metric string) string {
	switch {
	case metric == "temp", metric == "humidity":
		return "climate"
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

func (s *Server) historySeries(view string) ([]historySeries, error) {
	switch view {
	case "climate":
		return []historySeries{
			{Metric: "temp", Label: "Temperature", Unit: "°F", Color: "#e65100", Axis: "y", Decimals: 1},
			{Metric: "humidity", Label: "Humidity", Unit: "%", Color: "#1565c0", Axis: "y1", Decimals: 1},
		}, nil
	case "light":
		return []historySeries{
			{Metric: "lux", Label: "Lux (human-weighted)", Unit: "lux", Color: "#f9a825", Axis: "y", Decimals: 0},
			{Metric: "white", Label: "White (broadband)", Unit: "counts", Color: "#546e7a", Axis: "y1", Decimals: 0},
		}, nil
	case "spectrum":
		defs := make([]historySeries, 0, len(spectralBands))
		for i := range spectralBands {
			band := spectralBands[i]
			defs = append(defs, historySeries{
				Band: &band, Label: band.Label, Unit: "counts",
				Color: band.Color, Axis: "y", Decimals: 0,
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
				Metric: "soil:" + probe.Name, Label: probe.Name, Unit: "%",
				Color: seriesColors[i%len(seriesColors)], Axis: "y", Decimals: 1,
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
		var rawPoints []store.Point
		if def.Band != nil {
			data = bandBuckets(points, *def.Band, start, stepSec, buckets)
		} else {
			rawPoints = points[def.Metric]
			if def.OnOff {
				data = bucketPointsLast(rawPoints, start, stepSec, buckets)
			} else {
				data = bucketPoints(rawPoints, start, stepSec, buckets)
			}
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
	for _, def := range defs {
		if def.OnOff {
			payload.YOnOff = true
		}
	}
	return payload, stats, hasData, nil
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

// bandBuckets averages the channels in a band for each time bucket. Averaging
// per reading keeps the counts comparable across ranges: a one-day bucket and a
// one-hour bucket both show the band's typical counts, not a total that grows
// with the bucket size.
func bandBuckets(points map[string][]store.Point, band spectralBand, start, stepSec int64, buckets int) []*float64 {
	sums := make([]float64, buckets)
	samples := make([]int, buckets)
	for _, name := range band.Channels {
		seen := make([]int, buckets)
		for _, point := range points["spectrum:"+name] {
			index := int((point.Time.Unix() - start) / stepSec)
			if index < 0 || index >= buckets {
				continue
			}
			sums[index] += point.Value
			seen[index]++
		}
		for i, count := range seen {
			if count > samples[i] {
				samples[i] = count
			}
		}
	}
	out := make([]*float64, buckets)
	for i := range out {
		if samples[i] > 0 {
			value := sums[i] / float64(samples[i])
			out[i] = &value
		}
	}
	return out
}

func buildStats(def historySeries, points []store.Point, buckets []*float64) seriesStats {
	stats := seriesStats{Label: def.Label, Color: def.Color}
	var values []float64
	for _, value := range buckets {
		if value != nil {
			values = append(values, *value)
		}
	}

	switch {
	case len(values) == 0:
		stats.Latest, stats.Min, stats.Max, stats.Avg = "—", "—", "—", "—"
	case def.Band != nil, len(points) == 0:
		lo, hi := values[0], values[0]
		var sum float64
		for _, value := range values {
			if value < lo {
				lo = value
			}
			if value > hi {
				hi = value
			}
			sum += value
		}
		stats.Latest = formatStat(values[len(values)-1], def)
		stats.Min = formatStat(lo, def)
		stats.Max = formatStat(hi, def)
		stats.Avg = formatStat(sum/float64(len(values)), def)
	default:
		lo, hi := points[0].Value, points[0].Value
		for _, point := range points {
			if point.Value < lo {
				lo = point.Value
			}
			if point.Value > hi {
				hi = point.Value
			}
		}
		avg := 0.0
		for _, value := range values {
			avg += value
		}
		avg /= float64(len(values))
		stats.Latest = formatStat(points[len(points)-1].Value, def)
		stats.Min = formatStat(lo, def)
		stats.Max = formatStat(hi, def)
		if def.OnOff {
			on := 0.0
			for _, point := range points {
				on += point.Value
			}
			stats.Avg = fmt.Sprintf("%.0f%% on", on/float64(len(points))*100)
		} else {
			stats.Avg = formatStat(avg, def)
		}
	}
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
