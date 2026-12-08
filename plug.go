package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"
)

type PlugSnapshot struct {
	Name       string     `json:"name"`
	Kind       string     `json:"kind,omitempty"`
	On         bool       `json:"on"`
	OK         bool       `json:"ok"`
	Status     string     `json:"status"`
	LastAction *time.Time `json:"last_action,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// PlugDriver is one brand of smart plug. Everything brand-specific lives
// behind these four calls; retrying, status, locking and the snapshot the web
// layer reads are shared by every driver through PlugController. Adding a
// brand means writing a driver and listing it in newPlugDriver -- nothing in
// the timer, the dashboard or /status has to know it exists.
type PlugDriver interface {
	// Kind is the short identifier accepted by -plug-kind.
	Kind() string
	// Open resolves the device and returns the name to display. It is called
	// again after any failed call, because plugs change address or move their
	// HTTP port across a reboot.
	Open(ctx context.Context) (string, error)
	State(ctx context.Context) (bool, error)
	Set(ctx context.Context, on bool) error
}

// plugSettleAttempts is how many Open attempts may fail before the plug is
// called disconnected rather than connecting. Discovery takes seconds and
// regularly misses on the first try just after boot, so reporting
// "disconnected" straight away made the dashboard look broken for the first
// minute of every restart even though the plug turned up on its own.
const plugSettleAttempts = 2

// PlugController owns one plug: it keeps the resolved handle, re-opens it when
// a call fails, and derives the status the UI shows.
type PlugController struct {
	driver PlugDriver

	resolveMu sync.Mutex
	opMu      sync.Mutex
	stateMu   sync.RWMutex

	opened        bool
	attempts      int
	everConnected bool
	snap          PlugSnapshot
}

func NewPlugController(driver PlugDriver, name string) *PlugController {
	return &PlugController{
		driver: driver,
		snap:   PlugSnapshot{Name: name, Kind: driver.Kind()},
	}
}

// Connect warms up discovery in the background. Failures are not fatal: the
// timer retries on its next tick and the web service starts either way.
func (p *PlugController) Connect(ctx context.Context) {
	if err := p.ensure(ctx); err != nil {
		log.Printf("plug: %s: %v", p.driver.Kind(), err)
	}
}

func (p *PlugController) ensure(ctx context.Context) error {
	p.resolveMu.Lock()
	defer p.resolveMu.Unlock()
	if p.opened {
		return nil
	}

	name, err := p.driver.Open(ctx)

	p.stateMu.Lock()
	p.attempts++
	p.stateMu.Unlock()

	if err != nil {
		p.setError(err)
		return err
	}

	p.opened = true
	p.stateMu.Lock()
	if name != "" {
		p.snap.Name = name
	}
	p.everConnected = true
	p.stateMu.Unlock()
	p.setError(nil)
	log.Printf("plug: %s found %q", p.driver.Kind(), name)
	return nil
}

// drop forgets the resolved device so the next call re-opens it.
func (p *PlugController) drop() {
	p.resolveMu.Lock()
	p.opened = false
	p.resolveMu.Unlock()
}

func (p *PlugController) State(ctx context.Context) (bool, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	if err := p.ensure(ctx); err != nil {
		return false, err
	}

	on, err := p.driver.State(ctx)
	if err != nil {
		p.drop()
		p.setError(err)
		return false, err
	}

	p.stateMu.Lock()
	p.snap.On = on
	p.stateMu.Unlock()
	p.setError(nil)
	return on, nil
}

func (p *PlugController) Set(ctx context.Context, on bool) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	if err := p.ensure(ctx); err != nil {
		return err
	}

	if err := p.driver.Set(ctx, on); err != nil {
		p.drop()
		p.setError(err)
		return err
	}

	now := time.Now()
	p.stateMu.Lock()
	p.snap.On = on
	p.snap.LastAction = &now
	p.stateMu.Unlock()
	p.setError(nil)
	return nil
}

func (p *PlugController) Snapshot() PlugSnapshot {
	p.stateMu.RLock()
	defer p.stateMu.RUnlock()
	snap := p.snap
	switch {
	case snap.OK:
		snap.Status = statusOK
	case p.everConnected:
		// It answered before, so the last known on/off state is still worth
		// showing rather than blanking the card.
		snap.Status = statusWarning
	case p.attempts < plugSettleAttempts:
		snap.Status = statusConnecting
	default:
		snap.Status = statusDisconnected
	}
	return snap
}

// Label names the plug for the dashboard: its own name plus the driver it is
// reached through, so "not responding" says which device and which protocol.
func (s PlugSnapshot) Label() string {
	if s.Kind == "" {
		return s.Name
	}
	return s.Name + " (" + s.Kind + ")"
}

func (p *PlugController) setError(err error) {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	if err == nil {
		p.snap.OK = true
		p.snap.Error = ""
		return
	}
	p.snap.OK = false
	p.snap.Error = err.Error()
}

// plugKinds lists every -plug-kind the binary understands. Adding a driver
// means adding its name here and a case in newPlugDriver.
var plugKinds = []string{"wemo", "tasmota"}

func validPlugKind(kind string) bool {
	for _, known := range plugKinds {
		if kind == known {
			return true
		}
	}
	return false
}

// newPlugDriver builds the driver named by -plug-kind. Config has already
// checked the name and that host-only kinds were given a host.
func newPlugDriver(kind, name, host string) (PlugDriver, error) {
	switch kind {
	case "wemo":
		return NewWemoDriver(name, host), nil
	case "tasmota":
		return NewTasmotaDriver(host), nil
	}
	return nil, fmt.Errorf("unknown plug kind %q", kind)
}
