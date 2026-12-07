package main

import "time"

// sampleKind selects which devices a cycle should refresh. Each sensor has its
// own interval in Settings, so the loop only wakes the devices that are due.
type sampleKind uint8

const (
	sampleDHT sampleKind = 1 << iota
	sampleLight
	sampleSpectrum
	sampleSoil
	sampleAll = sampleDHT | sampleLight | sampleSpectrum | sampleSoil
)

// Intervals are the per-device polling periods. The DHT needs at least 2s
// between reads; the others can safely be much slower.
type Intervals struct {
	DHT      time.Duration
	Light    time.Duration
	Spectrum time.Duration
	Soil     time.Duration
}

func (iv Intervals) min() time.Duration {
	smallest := iv.DHT
	for _, d := range []time.Duration{iv.Light, iv.Spectrum, iv.Soil} {
		if d < smallest {
			smallest = d
		}
	}
	if smallest < time.Second {
		smallest = time.Second
	}
	return smallest
}
