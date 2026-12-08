package main

import (
	"fmt"
	"strconv"
	"strings"
)

// SoilConfig describes one capacitive probe on an ADS1115 input.
type SoilConfig struct {
	Name    string
	Channel int
	DryV    float64
	WetV    float64
}

func splitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// parseSoilConfig builds up to four probes from comma-separated flag values.
// Empty dry/wet lists fall back to 0 V and 3 V, preserving the old linear map.
func parseSoilConfig(names, dry, wet string) ([]SoilConfig, error) {
	nameList := splitList(names)
	if len(nameList) == 0 {
		nameList = []string{"soil1", "soil2", "soil3", "soil4"}
	}
	if len(nameList) > 4 {
		return nil, fmt.Errorf("at most 4 soil probes are supported (got %d)", len(nameList))
	}

	dryList := splitList(dry)
	if len(dryList) > 0 && len(dryList) != len(nameList) {
		return nil, fmt.Errorf("-soil-dry has %d values, want %d", len(dryList), len(nameList))
	}
	wetList := splitList(wet)
	if len(wetList) > 0 && len(wetList) != len(nameList) {
		return nil, fmt.Errorf("-soil-wet has %d values, want %d", len(wetList), len(nameList))
	}

	configs := make([]SoilConfig, 0, len(nameList))
	for i, name := range nameList {
		dryV, wetV := 0.0, 3.0
		if len(dryList) > 0 {
			value, err := strconv.ParseFloat(dryList[i], 64)
			if err != nil {
				return nil, fmt.Errorf("-soil-dry value %q: %w", dryList[i], err)
			}
			dryV = value
		}
		if len(wetList) > 0 {
			value, err := strconv.ParseFloat(wetList[i], 64)
			if err != nil {
				return nil, fmt.Errorf("-soil-wet value %q: %w", wetList[i], err)
			}
			wetV = value
		}
		if dryV == wetV {
			return nil, fmt.Errorf("probe %q: dry and wet voltages must differ", name)
		}
		configs = append(configs, SoilConfig{
			Name:    name,
			Channel: i,
			DryV:    dryV,
			WetV:    wetV,
		})
	}
	return configs, nil
}

// moisturePercent maps voltage to 0-100 using the probe's calibration. It works
// whether the probe reads higher or lower when wet (wetV may be < dryV).
func moisturePercent(voltage, dryV, wetV float64) float64 {
	if wetV == dryV {
		return 0
	}
	percent := (voltage - dryV) / (wetV - dryV) * 100
	if percent < 0 {
		return 0
	}
	if percent > 100 {
		return 100
	}
	return percent
}

// calibrationTolerance is how far past the dry or wet voltage a reading may
// drift before it is called out. A couple of percent absorbs ordinary noise at
// the ends of the range without hiding a probe that is genuinely off-scale.
const calibrationTolerance = 2.0

// outsideCalibration reports whether a voltage sits beyond the probe's
// calibrated span, which means moisturePercent clamped it to 0 or 100.
func outsideCalibration(voltage, dryV, wetV float64) bool {
	if wetV == dryV {
		return false
	}
	percent := (voltage - dryV) / (wetV - dryV) * 100
	return percent < -calibrationTolerance || percent > 100+calibrationTolerance
}

func soilMoisturePercent(voltage float64) float64 {
	return moisturePercent(voltage, 0, 3)
}
