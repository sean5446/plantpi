package main

import "context"

// SensorReader is the read side used by the web layer: a cached snapshot,
// never direct hardware access.
type SensorReader interface {
	Snapshot() SensorSnapshot
}

// Actuator is anything the schedule can switch on and off. The WeMo controller
// and the demo plug both implement it. A future status ring can be driven from
// the same snapshots without changing either of them.
type Actuator interface {
	Connect(context.Context)
	State(context.Context) (bool, error)
	Set(context.Context, bool) error
	Snapshot() PlugSnapshot
}
