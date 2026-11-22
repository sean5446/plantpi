package main

import "context"

// SensorReader is implemented by the Sensor monitor (which in turn can use any
// Sampler). It is the read side used by the web layer and status fan-out.
type SensorReader interface {
	Snapshot() SensorSnapshot
}

// Actuator is anything the schedule can switch on and off. The WeMo controller
// and the demo plug both implement it.
type Actuator interface {
	Connect(context.Context)
	State(context.Context) (bool, error)
	Set(context.Context, bool) error
	Snapshot() PlugSnapshot
}

// Indicator is a status display. No real indicator exists yet; a future
// NeoPixel ring would implement this and be registered with IndicatorFanout.
type Indicator interface {
	Publish(SystemStatus) error
}
