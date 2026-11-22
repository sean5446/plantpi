package main

import (
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type metricLink struct {
	Key   string
	Label string
}

type historyRow struct {
	Time  string
	Value string
}

type historyView struct {
	Now     string
	Metric  string
	Label   string
	Unit    string
	Range   string
	Metrics []metricLink
	Chart   template.HTML
	Rows    []historyRow
	Error   string
}

var baseMetrics = []metricLink{
	{"temp", "Temperature"},
	{"humidity", "Humidity"},
	{"lux", "Light level"},
	{"white", "Unfiltered light"},
	{"light", "Grow light on/off"},
}

func metricInfo(metric string) (label, unit string) {
	switch metric {
	case "temp":
		return "Temperature", "°F"
	case "humidity":
		return "Humidity", "%"
	case "lux":
		return "Light level", "lux"
	case "white":
		return "Unfiltered light", "counts"
	case "light":
		return "Grow light", "1 = on"
	}
	if strings.HasPrefix(metric, "spectrum:") {
		return strings.TrimPrefix(metric, "spectrum:"), "counts"
	}
	if strings.HasPrefix(metric, "soil:") {
		return strings.TrimPrefix(metric, "soil:") + " moisture", "%"
	}
	return metric, ""
}

func (s *Server) metricLinks() []metricLink {
	links := append([]metricLink(nil), baseMetrics...)
	for _, name := range as7343ChannelNames {
		links = append(links, metricLink{"spectrum:" + name, name})
	}
	for _, probe := range s.sensor.Snapshot().Soil {
		links = append(links, metricLink{"soil:" + probe.Name, probe.Name + " moisture"})
	}
	return links
}

func (s *Server) historyPage(w http.ResponseWriter, r *http.Request) {
	metric := r.URL.Query().Get("metric")
	if metric == "" {
		metric = "temp"
	}
	label, unit := metricInfo(metric)
	view := historyView{
		Now:     time.Now().Format("2006-01-02 15:04:05 MST"),
		Metric:  metric,
		Label:   label,
		Unit:    unit,
		Range:   "24h detail · 1y hourly",
		Metrics: s.metricLinks(),
		Chart:   chartSVG(nil),
	}
	points, err := s.history.Series(metric, time.Now().Add(-rollupRetention))
	if err != nil {
		view.Error = err.Error()
	} else {
		view.Chart = chartSVG(points)
		for i := len(points) - 1; i >= 0 && len(view.Rows) < 200; i-- {
			view.Rows = append(view.Rows, historyRow{
				Time:  points[i].Time.Format("2006-01-02 15:04:05"),
				Value: strconv.FormatFloat(points[i].Value, 'f', 1, 64),
			})
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "history.html", view); err != nil {
		log.Printf("rendering history: %v", err)
	}
}

// chartSVG renders a small server-side line chart; no JavaScript or plotting
// library is needed on the Pi.
func chartSVG(points []point) template.HTML {
	const width, height, pad = 800.0, 200.0, 36.0
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="History chart">`, width, height)
	if len(points) == 0 {
		b.WriteString(`<text x="20" y="100" class="axis">No readings yet</text></svg>`)
		return template.HTML(b.String())
	}

	lo, hi := points[0].Value, points[0].Value
	for _, p := range points {
		if p.Value < lo {
			lo = p.Value
		}
		if p.Value > hi {
			hi = p.Value
		}
	}
	if hi-lo < 1e-9 {
		lo, hi = lo-1, hi+1
	}
	for i := 0; i <= 4; i++ {
		y := pad + (height-2*pad)*float64(i)/4
		fmt.Fprintf(&b, `<line x1="%.0f" y1="%.1f" x2="%.0f" y2="%.1f" class="grid"/>`, pad, y, width-pad, y)
		fmt.Fprintf(&b, `<text x="2" y="%.1f" class="axis">%.1f</text>`, y+4, hi-(hi-lo)*float64(i)/4)
	}

	var path strings.Builder
	for i, p := range points {
		x := pad + (width-2*pad)*float64(i)/float64(max(1, len(points)-1))
		y := pad + (height-2*pad)*(hi-p.Value)/(hi-lo)
		if i == 0 {
			fmt.Fprintf(&path, "M%.1f,%.1f", x, y)
		} else {
			fmt.Fprintf(&path, " %.1f,%.1f", x, y)
		}
	}
	fmt.Fprintf(&b, `<path class="line" d="%s"/>`, path.String())
	fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="axis">%s</text>`, pad, height-4, points[0].Time.Format("15:04"))
	fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="axis" text-anchor="end">%s</text>`, width-pad, height-4, points[len(points)-1].Time.Format("15:04"))
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}
