package main

import (
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// sensorStatus embeds the raw readings and adds both the per-channel spectrum
// bands and the human/plant band summary the dashboard chart uses.
type sensorStatus struct {
	SensorSnapshot
	Spectrum []spectrumBand     `json:"spectrum"`
	Bands    []spectrumBandView `json:"spectrum_bands"`
}

type statusResponse struct {
	Time     time.Time     `json:"time"`
	Host     string        `json:"host"`
	Demo     bool          `json:"demo"`
	Status   string        `json:"status"`
	Warnings []string      `json:"warnings"`
	Sensor   sensorStatus  `json:"sensor"`
	Plug     PlugSnapshot  `json:"plug"`
	Schedule TimerSnapshot `json:"schedule"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	sensorSnap := s.sensor.Snapshot()
	plugSnap := s.plug.Snapshot()
	spectrum := buildSpectrum(sensorSnap)
	bands := buildSpectrumBands(sensorSnap.Channels)
	response := statusResponse{
		Time:     time.Now(),
		Host:     s.host,
		Demo:     s.demo,
		Status:   worstStatus(sensorSnap.Status, plugSnap.Status),
		Warnings: buildWarnings(sensorSnap, plugSnap),
		Sensor: sensorStatus{
			SensorSnapshot: sensorSnap,
			Spectrum:       spectrum,
			Bands:          bands.Bands,
		},
		Plug:     plugSnap,
		Schedule: s.timer.Snapshot(),
	}
	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("encoding status: %v", err)
	}
}
