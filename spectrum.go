package main

import "fmt"

// spectralBand groups the AS7343's narrow channels into bands that mean
// something to people: what is visible, and what plants actually use. The six
// VIS TL/BR aggregate channels are intentionally left out; they duplicate the
// wavelength channels and made the old dashboard harder to read.
type spectralBand struct {
	Key      string
	Label    string
	Range    string
	Color    string
	Channels []string
	Human    string // "visible", "barely visible", "invisible"
	Role     string // short plant-relevance tag
	PAR      bool   // 400-700 nm photosynthesis range
}

var spectralBands = []spectralBand{
	{
		Key:      "blue",
		Label:    "Blue",
		Range:    "405–475 nm",
		Color:    "#2f6bff",
		Channels: []string{"F1 405nm", "F2 425nm", "FZ 450nm", "F3 475nm"},
		Human:    "visible",
		Role:     "chlorophyll",
		PAR:      true,
	},
	{
		Key:      "green",
		Label:    "Green",
		Range:    "515–555 nm",
		Color:    "#00b36b",
		Channels: []string{"F4 515nm", "F5 550nm", "FY 555nm"},
		Human:    "visible",
		Role:     "canopy",
		PAR:      true,
	},
	{
		Key:      "red",
		Label:    "Red",
		Range:    "600–690 nm",
		Color:    "#ff3b2f",
		Channels: []string{"FXL 600nm", "F6 640nm", "F7 690nm"},
		Human:    "visible",
		Role:     "photosynthesis",
		PAR:      true,
	},
	{
		Key:      "far-red",
		Label:    "Far-red",
		Range:    "745 nm",
		Color:    "#b32418",
		Channels: []string{"F8 745nm"},
		Human:    "barely visible",
		Role:     "shade signal",
		PAR:      false,
	},
	{
		Key:      "nir",
		Label:    "NIR",
		Range:    "855 nm",
		Color:    "#5d4037",
		Channels: []string{"NIR 855nm"},
		Human:    "invisible",
		Role:     "not used",
		PAR:      false,
	},
}

// spectrumBandView is one aggregated band, used by the dashboard and /status.
type spectrumBandView struct {
	Key          string  `json:"key"`
	Label        string  `json:"label"`
	Range        string  `json:"range"`
	Color        string  `json:"color"`
	Value        float64 `json:"counts"`
	Percent      float64 `json:"relative_pct"`
	Share        float64 `json:"share_pct"`
	Human        string  `json:"human"`
	Role         string  `json:"role"`
	HumanVisible bool    `json:"human_visible"`
	PAR          bool    `json:"par"`
}

// spectrumSummary is the dashboard-sized view of the sensor's spectrum.
type spectrumSummary struct {
	Bands    []spectrumBandView `json:"bands"`
	Total    float64            `json:"total_counts"`
	PARShare float64            `json:"par_pct"`
	Peak     float64            `json:"peak_counts"`
}

// buildSpectrumBands aggregates the raw AS7343 channel order into the five
// human/plant bands. It returns zero-valued bands when the sensor is absent so
// the template can decide whether to render them.
func buildSpectrumBands(channels []uint16) spectrumSummary {
	byName := make(map[string]float64, len(channels))
	for i, value := range channels {
		if i < len(as7343ChannelNames) {
			byName[as7343ChannelNames[i]] = float64(value)
		}
	}

	summary := spectrumSummary{Bands: make([]spectrumBandView, 0, len(spectralBands))}
	var par float64
	for _, band := range spectralBands {
		var value float64
		for _, name := range band.Channels {
			value += byName[name]
		}
		if value > summary.Peak {
			summary.Peak = value
		}
		summary.Total += value
		if band.PAR {
			par += value
		}
		summary.Bands = append(summary.Bands, spectrumBandView{
			Key:          band.Key,
			Label:        band.Label,
			Range:        band.Range,
			Color:        band.Color,
			Value:        value,
			Human:        band.Human,
			Role:         band.Role,
			HumanVisible: band.Human == "visible" || band.Human == "barely visible",
			PAR:          band.PAR,
		})
	}

	if summary.Total > 0 {
		summary.PARShare = par / summary.Total * 100
	}
	for i := range summary.Bands {
		band := &summary.Bands[i]
		if summary.Peak > 0 {
			band.Percent = band.Value / summary.Peak * 100
		}
		if summary.Total > 0 {
			band.Share = band.Value / summary.Total * 100
		}
		if band.Value > 0 && band.Percent < 2 {
			band.Percent = 2 // keep tiny readings visible
		}
	}
	return summary
}

// Note is the long explanation shown as a tooltip on the dashboard, kept out
// of the visible layout so the spectrum stays a visual, not a paragraph.
func (s spectrumSummary) Note() string {
	return fmt.Sprintf("Five bands that matter to people and plants. %.0f%% of the measured light is in the photosynthesis range (400–700 nm). Human vision: blue through red. Plants: blue and red drive photosynthesis, green penetrates the canopy, far-red signals shade, and NIR is not used. Counts are relative sensor values, not calibrated PAR/PPFD.", s.PARShare)
}

// metrics returns the store keys needed to rebuild this band over time.
func (b spectralBand) metrics() []string {
	out := make([]string, len(b.Channels))
	for i, name := range b.Channels {
		out[i] = "spectrum:" + name
	}
	return out
}
