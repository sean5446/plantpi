package main

import "context"

// SensorReader is implemented by both the real background sampler and the
// fake demo sampler, so the web layer can run against either.
type SensorReader interface {
	Snapshot() SensorSnapshot
}

// PlugControl is implemented by the WeMo controller and the demo plug.
type PlugControl interface {
	Connect(context.Context)
	State(context.Context) (bool, error)
	Set(context.Context, bool) error
	Snapshot() PlugSnapshot
}
