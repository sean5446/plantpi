package main

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"plantpi/internal/store"
)

func f64(v float64) *float64 { return &v }

func u16(v uint16) *uint16 { return &v }

func TestHistoryChartBucketsAndStats(t *testing.T) {
	history, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()

	now := time.Now()
	blueIndex := 0 // "FZ 450nm" is the first AS7343 channel
	for i := 0; i < 3; i++ {
		channels := make([]uint16, len(as7343ChannelNames))
		channels[blueIndex] = uint16(100 + i)
		reading := store.Reading{
			Time:         now.Add(-time.Duration(i) * time.Minute),
			TemperatureF: f64(70 + float64(i)),
			HumidityPct:  f64(40),
			Lux:          f64(100),
			WhiteCount:   u16(50),
			Channels:     channels,
			Soil:         []store.Soil{{Name: "Plant A", Percent: 30}},
			LightOn:      i == 0,
		}
		if err := history.Save(reading); err != nil {
			t.Fatal(err)
		}
	}

	server := &Server{history: history}
	rng, _ := rangeByKey("24h")
	defs, err := server.historySeries("climate")
	if err != nil {
		t.Fatal(err)
	}
	payload, stats, hasData, err := server.historyChart(defs, rng)
	if err != nil {
		t.Fatal(err)
	}
	if !hasData || len(payload.Series) != 2 {
		t.Fatalf("climate chart: hasData=%v series=%d", hasData, len(payload.Series))
	}
	if stats[0].Latest != "70.0 °F" || stats[0].Min != "70.0 °F" || stats[0].Max != "72.0 °F" || stats[1].Latest != "40.0%" {
		t.Errorf("climate stats = %+v", stats)
	}

	spectrumDefs, err := server.historySeries("spectrum")
	if err != nil {
		t.Fatal(err)
	}
	spectrum, _, hasData, err := server.historyChart(spectrumDefs, rng)
	if err != nil {
		t.Fatal(err)
	}
	if !hasData || len(spectrum.Series) != len(spectralBands) {
		t.Fatalf("spectrum chart: hasData=%v series=%d", hasData, len(spectrum.Series))
	}
	var blueValues []float64
	for _, value := range spectrum.Series[0].Data {
		if value != nil {
			blueValues = append(blueValues, *value)
		}
	}
	if len(blueValues) != 3 {
		t.Errorf("blue band has %d points, want 3", len(blueValues))
	}
	for _, value := range blueValues {
		if value < 100 || value > 102 {
			t.Errorf("blue band value %v outside the seeded range", value)
		}
	}
}

func TestMetricViewMapping(t *testing.T) {
	for metric, want := range map[string]string{
		"temp":              "climate",
		"humidity":          "climate",
		"lux":               "light",
		"white":             "light",
		"light":             "grow-light",
		"spectrum:F1 405nm": "spectrum",
		"soil:Plant A":      "moisture",
		"":                  "climate",
		"unknown":           "climate",
	} {
		if got := metricView(metric); got != want {
			t.Errorf("metricView(%q) = %q, want %q", metric, got, want)
		}
	}
}

func TestRangeByKeyDefaults(t *testing.T) {
	rng, ok := rangeByKey("7d")
	if !ok || rng.Dur != 7*24*time.Hour || rng.Step != time.Hour {
		t.Fatalf("rangeByKey(7d) = %+v, %v", rng, ok)
	}
	if _, ok := rangeByKey("nope"); ok {
		t.Error("rangeByKey accepted an unknown range")
	}
}

func TestBucketPointsKeepsGaps(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	points := []store.Point{
		{Time: base, Value: 10},
		{Time: base.Add(30 * time.Second), Value: 20},
		{Time: base.Add(2 * time.Minute), Value: 30},
	}
	buckets := bucketPoints(points, base.Unix(), 60, 4)
	if buckets[0] == nil || *buckets[0] != 15 {
		t.Errorf("bucket 0 = %v, want average 15", buckets[0])
	}
	if buckets[1] != nil {
		t.Errorf("bucket 1 = %v, want a gap", *buckets[1])
	}
	if buckets[2] == nil || *buckets[2] != 30 {
		t.Errorf("bucket 2 = %v, want 30", buckets[2])
	}
	if buckets[3] != nil {
		t.Errorf("bucket 3 = %v, want a gap", *buckets[3])
	}
}

func TestBucketPointsLast(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	points := []store.Point{
		{Time: base, Value: 0},
		{Time: base.Add(30 * time.Second), Value: 1},
		{Time: base.Add(time.Minute), Value: 0},
	}
	buckets := bucketPointsLast(points, base.Unix(), 60, 2)
	if buckets[0] == nil || *buckets[0] != 1 {
		t.Errorf("bucket 0 = %v, want the last state (1)", buckets[0])
	}
	if buckets[1] == nil || *buckets[1] != 0 {
		t.Errorf("bucket 1 = %v, want the last state (0)", buckets[1])
	}
}

func TestBandPointsSumChannelsPerReading(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	band := spectralBands[0] // Blue has four channels
	points := map[string][]store.Point{
		"spectrum:" + band.Channels[0]: {{Time: base, Value: 100}, {Time: base.Add(time.Minute), Value: 200}},
		"spectrum:" + band.Channels[1]: {{Time: base, Value: 50}, {Time: base.Add(time.Minute), Value: 100}},
		"spectrum:" + band.Channels[2]: {{Time: base, Value: 25}, {Time: base.Add(time.Minute), Value: 50}},
		"spectrum:" + band.Channels[3]: {{Time: base, Value: 10}, {Time: base.Add(time.Minute), Value: 20}},
	}
	raw := bandPoints(points, band)
	if len(raw) != 2 {
		t.Fatalf("got %d band points, want 2", len(raw))
	}
	if raw[0].Value != 185 || raw[1].Value != 370 {
		t.Errorf("band points = %v, want 185 then 370", raw)
	}
	if !raw[0].Time.Before(raw[1].Time) {
		t.Error("band points are not in time order")
	}

	// Bucketing a band is now the same code path as any other series.
	buckets := bucketPoints(raw, base.Unix(), 60, 3)
	if buckets[0] == nil || *buckets[0] != 185 {
		t.Errorf("band bucket 0 = %v, want 185", buckets[0])
	}
	if buckets[1] == nil || *buckets[1] != 370 {
		t.Errorf("band bucket 1 = %v, want 370 (not scaled by bucket size)", buckets[1])
	}
	if buckets[2] != nil {
		t.Errorf("empty band bucket = %v, want a gap", *buckets[2])
	}
}

func TestBuildStatsForBand(t *testing.T) {
	def := historySeries{Label: "Blue", Unit: "counts", Decimals: 0, Band: &spectralBands[0]}
	values := []float64{100, 300}
	buckets := []*float64{&values[0], &values[1]}
	now := time.Now()
	points := []store.Point{{Time: now, Value: 100}, {Time: now.Add(time.Minute), Value: 300}}
	stats := buildStats(def, points, buckets)
	if stats.Latest != "300 counts" || stats.Min != "100 counts" || stats.Max != "300 counts" || stats.Avg != "200 counts" {
		t.Errorf("band stats = %+v", stats)
	}
}

func TestBuildStatsForGrowLight(t *testing.T) {
	def := historySeries{Label: "Grow light", OnOff: true}
	now := time.Now()
	points := []store.Point{{Time: now, Value: 0}, {Time: now.Add(time.Minute), Value: 1}}
	values := []float64{0, 1}
	buckets := []*float64{&values[0], &values[1]}
	stats := buildStats(def, points, buckets)
	if stats.Latest != "On" || stats.Min != "Off" || stats.Max != "On" {
		t.Errorf("grow light latest/min/max = %+v, want On/Off/On", stats)
	}
	if stats.Avg != "50% on" {
		t.Errorf("grow light average = %q, want 50%% on", stats.Avg)
	}
}

// Charts are framed against a fixed range so a still room is not drawn as a
// storm. The framing has to reach the browser per axis, and it has to be a
// suggestion rather than a limit.
func TestHistoryChartFramesAxesAgainstFixedRanges(t *testing.T) {
	server := &Server{}
	for _, tc := range []struct {
		view         string
		yMin, yMax   *float64
		y1Min, y1Max *float64
	}{
		// Temperature is a window either side of room temperature; humidity on
		// the right-hand axis gets the full percentage domain.
		{"climate", tempMin, tempMax, percentMin, percentMax},
		// Light is anchored at zero and left open at the top.
		{"light", countMin, nil, countMin, nil},
		// Every spectral band shares one anchored-at-zero axis.
		{"spectrum", countMin, nil, nil, nil},
	} {
		defs, err := server.historySeries(tc.view)
		if err != nil {
			t.Fatalf("%s: %v", tc.view, err)
		}
		gotYMin, gotYMax := axisFraming(defs, "y")
		gotY1Min, gotY1Max := axisFraming(defs, "y1")
		for _, got := range []struct {
			name      string
			got, want *float64
		}{
			{"y min", gotYMin, tc.yMin},
			{"y max", gotYMax, tc.yMax},
			{"y1 min", gotY1Min, tc.y1Min},
			{"y1 max", gotY1Max, tc.y1Max},
		} {
			if !sameBound(got.got, got.want) {
				t.Errorf("%s %s = %s, want %s", tc.view, got.name, showBound(got.got), showBound(got.want))
			}
		}
	}
}

// The grow light draws On/Off against a fixed 0..1 axis of its own, so it must
// not pick up a numeric framing that would fight with it.
func TestGrowLightChartCarriesNoFraming(t *testing.T) {
	server := &Server{}
	defs, err := server.historySeries("grow-light")
	if err != nil {
		t.Fatal(err)
	}
	min, max := axisFraming(defs, "y")
	if min != nil || max != nil {
		t.Errorf("grow light framing = %s..%s, want none", showBound(min), showBound(max))
	}
}

// Framing must never crop a reading: readings far outside the suggested range
// still reach the browser, which widens the axis to fit them.
func TestFramingDoesNotClipOutlyingReadings(t *testing.T) {
	history, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()

	// A cold snap well below the suggested floor, and a heatwave above its ceiling.
	for i, tempF := range []float64{41, 103} {
		reading := store.Reading{
			Time:         time.Now().Add(-time.Duration(i) * time.Minute),
			TemperatureF: f64(tempF),
			HumidityPct:  f64(40),
		}
		if err := history.Save(reading); err != nil {
			t.Fatal(err)
		}
	}

	server := &Server{history: history}
	rng, _ := rangeByKey("24h")
	defs, err := server.historySeries("climate")
	if err != nil {
		t.Fatal(err)
	}
	payload, _, hasData, err := server.historyChart(defs, rng)
	if err != nil {
		t.Fatal(err)
	}
	if !hasData {
		t.Fatal("no data charted")
	}
	if payload.YMin == nil || *payload.YMin != 60 || payload.YMax == nil || *payload.YMax != 90 {
		t.Fatalf("temperature framing = %s..%s, want 60..90", showBound(payload.YMin), showBound(payload.YMax))
	}
	var low, high bool
	for _, value := range payload.Series[0].Data {
		if value == nil {
			continue
		}
		if *value < 60 {
			low = true
		}
		if *value > 90 {
			high = true
		}
	}
	if !low || !high {
		t.Error("readings outside the framing were not sent to the chart")
	}
}

func sameBound(got, want *float64) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == *want
}

func showBound(value *float64) string {
	if value == nil {
		return "none"
	}
	return strconv.FormatFloat(*value, 'f', -1, 64)
}
