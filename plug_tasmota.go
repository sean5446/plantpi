package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// tasmotaDriver talks to a Tasmota-flashed plug over its HTTP command API.
// Tasmota has no discovery protocol here, so the host is configuration rather
// than something to search for: -plug-host is required.
type tasmotaDriver struct {
	host   string
	client *http.Client
}

func NewTasmotaDriver(host string) *tasmotaDriver {
	return &tasmotaDriver{
		host:   host,
		client: &http.Client{Timeout: 3 * time.Second},
	}
}

func (d *tasmotaDriver) Kind() string { return "tasmota" }

// command runs one Tasmota command and decodes its JSON reply.
func (d *tasmotaDriver) command(ctx context.Context, cmnd string, out any) error {
	base := d.host
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	endpoint := strings.TrimSuffix(base, "/") + "/cm?cmnd=" + url.QueryEscape(cmnd)

	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(callCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	response, err := d.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("tasmota %s: HTTP %d", cmnd, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("tasmota %s: %w", cmnd, err)
	}
	return nil
}

func (d *tasmotaDriver) Open(ctx context.Context) (string, error) {
	var status struct {
		Status struct {
			DeviceName   string `json:"DeviceName"`
			FriendlyName any    `json:"FriendlyName"`
		} `json:"Status"`
	}
	if err := d.command(ctx, "Status", &status); err != nil {
		return "", err
	}
	if name := status.Status.DeviceName; name != "" {
		return name, nil
	}
	// FriendlyName is a list on multi-relay devices and a bare string on some
	// firmware versions, so take the first usable entry either way.
	switch value := status.Status.FriendlyName.(type) {
	case string:
		return value, nil
	case []any:
		if len(value) > 0 {
			if name, ok := value[0].(string); ok {
				return name, nil
			}
		}
	}
	return d.host, nil
}

func (d *tasmotaDriver) State(ctx context.Context) (bool, error) {
	var reply struct {
		Power string `json:"POWER"`
	}
	if err := d.command(ctx, "Power", &reply); err != nil {
		return false, err
	}
	switch strings.ToUpper(reply.Power) {
	case "ON":
		return true, nil
	case "OFF":
		return false, nil
	}
	return false, fmt.Errorf("tasmota: unexpected power state %q", reply.Power)
}

func (d *tasmotaDriver) Set(ctx context.Context, on bool) error {
	command := "Power Off"
	if on {
		command = "Power On"
	}
	var reply struct {
		Power string `json:"POWER"`
	}
	if err := d.command(ctx, command, &reply); err != nil {
		return err
	}
	if wanted := map[bool]string{true: "ON", false: "OFF"}[on]; !strings.EqualFold(reply.Power, wanted) {
		return fmt.Errorf("tasmota: asked for %s, device reports %q", wanted, reply.Power)
	}
	return nil
}
