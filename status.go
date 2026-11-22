package main

import (
	"context"
	"log"
	"sync"
	"time"
)

// SystemStatus is the small read-only view an indicator needs. It is built
// from the same snapshots as /status, so displays cannot disagree with the UI.
type SystemStatus struct {
	Time         time.Time
	Host         string
	Demo         bool
	Status       string
	Warnings     []string
	SensorStatus string
	LightOn      bool
	LightStatus  string
	Schedule     TimerSnapshot
}

// BuildSystemStatus collects one status view from the current components.
func BuildSystemStatus(reader SensorReader, plug Actuator, timer *Timer, host string, demo bool) SystemStatus {
	sensorSnap := reader.Snapshot()
	plugSnap := plug.Snapshot()
	return SystemStatus{
		Time:         time.Now(),
		Host:         host,
		Demo:         demo,
		Status:       worstStatus(sensorSnap.Status, plugSnap.Status),
		Warnings:     buildWarnings(sensorSnap, plugSnap),
		SensorStatus: sensorSnap.Status,
		LightOn:      plugSnap.On,
		LightStatus:  plugSnap.Status,
		Schedule:     timer.Snapshot(),
	}
}

// IndicatorFanout fans one status view out to every registered indicator.
// It has no hardware knowledge and needs no extra sensor goroutine.
type IndicatorFanout struct {
	mu         sync.RWMutex
	indicators []Indicator
	current    func() SystemStatus
}

func NewIndicatorFanout(current func() SystemStatus) *IndicatorFanout {
	return &IndicatorFanout{current: current}
}

func (f *IndicatorFanout) Add(indicator Indicator) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.indicators = append(f.indicators, indicator)
}

func (f *IndicatorFanout) Publish() {
	status := f.current()
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, indicator := range f.indicators {
		if err := indicator.Publish(status); err != nil {
			log.Printf("indicator: %v", err)
		}
	}
}

func (f *IndicatorFanout) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Second
	}
	f.Publish()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.Publish()
		}
	}
}
