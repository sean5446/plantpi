package main

import (
	"context"
	"net/http"
	"time"

	"github.com/duncanite/go-wemo/ssdp"
	"github.com/duncanite/go-wemo/wemo"
)

// wemoDriver talks to a Belkin WeMo switch, found either by SSDP discovery on
// its friendly name or opened directly at a known host.
type wemoDriver struct {
	name   string
	host   string
	client *http.Client
	plug   *wemo.Plug
}

func NewWemoDriver(name, host string) *wemoDriver {
	return &wemoDriver{
		name: name,
		host: host,
		client: &http.Client{
			Timeout: 3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (d *wemoDriver) Kind() string { return "wemo" }

func (d *wemoDriver) Open(ctx context.Context) (string, error) {
	findCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	if d.host != "" {
		plug, err := wemo.Open(findCtx, d.client, d.host)
		if err != nil {
			return "", err
		}
		d.plug = plug
		return plug.FriendlyName, nil
	}

	plugs, _, err := wemo.Discover(findCtx, d.client, ssdp.Options{
		SearchTarget: ssdp.Belkin,
		Wait:         3 * time.Second,
	})
	if err != nil {
		return "", err
	}
	plug, err := wemo.ByName(plugs, d.name)
	if err != nil {
		return "", err
	}
	d.plug = plug
	return plug.FriendlyName, nil
}

func (d *wemoDriver) State(ctx context.Context) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	on, _, err := d.plug.State(callCtx)
	return on, err
}

func (d *wemoDriver) Set(ctx context.Context, on bool) error {
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return d.plug.SetState(callCtx, on, 0)
}
