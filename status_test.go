package main

import (
	"strings"
	"sync"
	"testing"
)

type fakeIndicator struct {
	mu       sync.Mutex
	received []SystemStatus
}

func (f *fakeIndicator) Publish(status SystemStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.received = append(f.received, status)
	return nil
}

func TestIndicatorFanoutPublishesCurrentStatus(t *testing.T) {
	soil, err := parseSoilConfig("Plant A,Plant B,Plant C,Plant D", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sensor := NewSensor(NewDemoSampler(soil, true), soil)
	sensor.SampleNow()
	plug := NewDemoPlug()
	timer := NewTimer(plug)

	indicator := &fakeIndicator{}
	fanout := NewIndicatorFanout(func() SystemStatus {
		return BuildSystemStatus(sensor, plug, timer, "test-host", true)
	})
	fanout.Add(indicator)
	fanout.Publish()

	indicator.mu.Lock()
	defer indicator.mu.Unlock()
	if len(indicator.received) != 1 {
		t.Fatalf("got %d publishes, want 1", len(indicator.received))
	}
	status := indicator.received[0]
	if status.Host != "test-host" || !status.Demo {
		t.Errorf("unexpected origin: %+v", status)
	}
	if status.Status != statusWarning || status.SensorStatus != statusWarning {
		t.Errorf("unexpected status: %+v", status)
	}
	if status.LightStatus != statusOK || status.LightOn {
		t.Errorf("unexpected light state: %+v", status)
	}
	warnings := strings.Join(status.Warnings, " | ")
	if !strings.Contains(warnings, "Plant C: disconnected") {
		t.Errorf("warnings %q missing disconnected probe", warnings)
	}
	if status.Schedule.On != "18:00" || status.Schedule.Off != "23:00" {
		t.Errorf("unexpected schedule: %+v", status.Schedule)
	}
}
