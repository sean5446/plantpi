package main

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"plantpi/internal/camera"
)

// sensorStatus embeds the raw readings and adds both the per-channel spectrum
// bands and the human/plant band summary the dashboard chart uses.
type sensorStatus struct {
	SensorSnapshot
	Spectrum []spectrumBand     `json:"spectrum"`
	Bands    []spectrumBandView `json:"spectrum_bands"`
}

type statusResponse struct {
	Time     time.Time       `json:"time"`
	Host     string          `json:"host"`
	Demo     bool            `json:"demo"`
	Status   string          `json:"status"`
	Warnings []string        `json:"warnings"`
	Sensor   sensorStatus    `json:"sensor"`
	Plug     PlugSnapshot    `json:"plug"`
	Camera   camera.Snapshot `json:"camera"`
	Schedule TimerSnapshot   `json:"schedule"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	sensorSnap := s.sensor.Snapshot()
	plugSnap := s.plug.Snapshot()
	cameraSnap := s.cameraSnapshot()
	timerSnap := s.timer.Snapshot()
	spectrum := buildSpectrum(sensorSnap)
	bands := buildSpectrumBands(sensorSnap.Channels)
	response := statusResponse{
		Time:     time.Now(),
		Host:     s.host,
		Demo:     s.demo,
		Status:   overallStatus(sensorSnap.Status, plugSnap.Status, cameraSnap.Status),
		Warnings: appendCameraWarning(buildWarnings(sensorSnap, plugSnap, timerSnap), cameraSnap),
		Sensor: sensorStatus{
			SensorSnapshot: sensorSnap,
			Spectrum:       spectrum,
			Bands:          bands.Bands,
		},
		Plug:     plugSnap,
		Camera:   cameraSnap,
		Schedule: timerSnap,
	}
	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("encoding status: %v", err)
	}
}
