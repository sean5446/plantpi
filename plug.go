package main

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/duncanite/go-wemo/ssdp"
	"github.com/duncanite/go-wemo/wemo"
)

type PlugSnapshot struct {
	Name       string     `json:"name"`
	On         bool       `json:"on"`
	OK         bool       `json:"ok"`
	Status     string     `json:"status"`
	LastAction *time.Time `json:"last_action,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// PlugController keeps one discovered WeMo plug, re-opening it on demand if a
// call fails (plugs move their HTTP port after a reboot).
type PlugController struct {
	name   string
	host   string
	client *http.Client

	resolveMu sync.Mutex
	opMu      sync.Mutex
	stateMu   sync.RWMutex

	plug *wemo.Plug
	snap PlugSnapshot
}

func NewPlugController(name, host string) *PlugController {
	return &PlugController{
		name: name,
		host: host,
		client: &http.Client{
			Timeout: 3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		snap: PlugSnapshot{Name: name},
	}
}

// Connect warms up discovery in the background. Failures are not fatal: the
// timer and web service still start and the plug is retried later.
func (p *PlugController) Connect(ctx context.Context) {
	if err := p.ensure(ctx); err != nil {
		log.Printf("wemo: %v", err)
	}
}

func (p *PlugController) ensure(ctx context.Context) error {
	p.resolveMu.Lock()
	defer p.resolveMu.Unlock()

	if p.plug != nil {
		return nil
	}

	findCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	var (
		plug *wemo.Plug
		err  error
	)

	if p.host != "" {
		plug, err = wemo.Open(findCtx, p.client, p.host)
	} else {
		var plugs []*wemo.Plug
		plugs, _, err = wemo.Discover(findCtx, p.client, ssdp.Options{
			SearchTarget: ssdp.Belkin,
			Wait:         3 * time.Second,
		})
		if err == nil {
			plug, err = wemo.ByName(plugs, p.name)
		}
	}
	if err != nil {
		p.setError(err)
		return err
	}

	p.plug = plug
	p.stateMu.Lock()
	p.snap.Name = plug.FriendlyName
	p.stateMu.Unlock()
	p.setError(nil)
	log.Printf("wemo: found %q", plug.FriendlyName)
	return nil
}

func (p *PlugController) current() *wemo.Plug {
	p.resolveMu.Lock()
	defer p.resolveMu.Unlock()
	return p.plug
}

func (p *PlugController) drop() {
	p.resolveMu.Lock()
	p.plug = nil
	p.resolveMu.Unlock()
}

func (p *PlugController) State(ctx context.Context) (bool, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	if err := p.ensure(ctx); err != nil {
		return false, err
	}

	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	on, _, err := p.current().State(callCtx)
	if err != nil {
		p.drop()
		p.setError(err)
		return false, err
	}

	p.setOn(on)
	p.setError(nil)
	return on, nil
}

func (p *PlugController) Set(ctx context.Context, on bool) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	if err := p.ensure(ctx); err != nil {
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if err := p.current().SetState(callCtx, on, 0); err != nil {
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
	if snap.OK {
		snap.Status = statusOK
	} else if snap.LastAction != nil {
		snap.Status = statusWarning
	} else {
		snap.Status = statusDisconnected
	}
	return snap
}

func (p *PlugController) setOn(on bool) {
	p.stateMu.Lock()
	p.snap.On = on
	p.stateMu.Unlock()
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
