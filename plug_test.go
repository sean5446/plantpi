package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeDriver lets a test decide exactly when Open starts succeeding.
type fakeDriver struct {
	mu       sync.Mutex
	openErr  error
	opens    int
	on       bool
	stateErr error
}

func (d *fakeDriver) Kind() string { return "fake" }

func (d *fakeDriver) Open(context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opens++
	if d.openErr != nil {
		return "", d.openErr
	}
	return "Fake Plug", nil
}

func (d *fakeDriver) State(context.Context) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.on, d.stateErr
}

func (d *fakeDriver) Set(_ context.Context, on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.on = on
	return nil
}

// A plug that has never answered should read as "connecting" for the first few
// attempts. Reporting "disconnected" straight away made a restart look broken
// while SSDP discovery was still running.
func TestPlugReportsConnectingBeforeItSettles(t *testing.T) {
	driver := &fakeDriver{openErr: errors.New("no route to host")}
	plug := NewPlugController(driver, "Grow light")

	if got := plug.Snapshot().Status; got != statusConnecting {
		t.Errorf("status before any attempt = %q, want %q", got, statusConnecting)
	}

	plug.Connect(context.Background())
	if got := plug.Snapshot().Status; got != statusConnecting {
		t.Errorf("status after 1 failed attempt = %q, want %q", got, statusConnecting)
	}

	plug.Connect(context.Background())
	if got := plug.Snapshot().Status; got != statusDisconnected {
		t.Errorf("status after %d failed attempts = %q, want %q", plugSettleAttempts, got, statusDisconnected)
	}

	// A plug that turns up late recovers without a restart.
	driver.mu.Lock()
	driver.openErr = nil
	driver.mu.Unlock()
	plug.Connect(context.Background())
	snap := plug.Snapshot()
	if snap.Status != statusOK || snap.Name != "Fake Plug" {
		t.Errorf("after the plug appeared = %+v", snap)
	}
}

// Once a plug has answered, a later failure is a warning rather than a
// disconnect, because the last known on/off state is still worth showing.
func TestPlugFailureAfterConnectingIsAWarning(t *testing.T) {
	driver := &fakeDriver{}
	plug := NewPlugController(driver, "Grow light")
	if err := plug.Set(context.Background(), true); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if got := plug.Snapshot().Status; got != statusOK {
		t.Fatalf("status after a good Set = %q", got)
	}

	driver.mu.Lock()
	driver.stateErr = errors.New("connection refused")
	driver.mu.Unlock()
	if _, err := plug.State(context.Background()); err == nil {
		t.Fatal("State should have failed")
	}
	snap := plug.Snapshot()
	if snap.Status != statusWarning {
		t.Errorf("status after a failed call = %q, want %q", snap.Status, statusWarning)
	}
	if !snap.On {
		t.Error("the last known state should survive a failed call")
	}
}

// A failed call drops the resolved handle so the next one re-opens the device,
// which is how a plug that moved its HTTP port is picked up again.
func TestPlugReopensAfterAFailedCall(t *testing.T) {
	driver := &fakeDriver{stateErr: errors.New("boom")}
	plug := NewPlugController(driver, "Grow light")
	_, _ = plug.State(context.Background())
	_, _ = plug.State(context.Background())
	driver.mu.Lock()
	defer driver.mu.Unlock()
	if driver.opens != 2 {
		t.Errorf("Open called %d times, want 2", driver.opens)
	}
}

func TestPlugKindValidation(t *testing.T) {
	for _, kind := range plugKinds {
		if !validPlugKind(kind) {
			t.Errorf("%q should be valid", kind)
		}
		if _, err := newPlugDriver(kind, "name", "10.0.0.5"); err != nil {
			t.Errorf("newPlugDriver(%q): %v", kind, err)
		}
	}
	if validPlugKind("kasa") {
		t.Error("kasa is not implemented yet and should not validate")
	}
	if _, err := newPlugDriver("kasa", "name", "10.0.0.5"); err == nil {
		t.Error("newPlugDriver should reject an unknown kind")
	}
}

func TestTasmotaDriver(t *testing.T) {
	var lastCommand string
	on := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastCommand = r.URL.Query().Get("cmnd")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case lastCommand == "Status":
			_, _ = w.Write([]byte(`{"Status":{"DeviceName":"Shelf light","FriendlyName":["Shelf light"]}}`))
		case strings.EqualFold(lastCommand, "Power On"):
			on = true
			_, _ = w.Write([]byte(`{"POWER":"ON"}`))
		case strings.EqualFold(lastCommand, "Power Off"):
			on = false
			_, _ = w.Write([]byte(`{"POWER":"OFF"}`))
		default:
			if on {
				_, _ = w.Write([]byte(`{"POWER":"ON"}`))
			} else {
				_, _ = w.Write([]byte(`{"POWER":"OFF"}`))
			}
		}
	}))
	defer server.Close()

	driver := NewTasmotaDriver(strings.TrimPrefix(server.URL, "http://"))
	ctx := context.Background()

	name, err := driver.Open(ctx)
	if err != nil || name != "Shelf light" {
		t.Fatalf("Open = %q, %v", name, err)
	}
	if state, err := driver.State(ctx); err != nil || state {
		t.Fatalf("initial State = %v, %v, want false", state, err)
	}
	if err := driver.Set(ctx, true); err != nil {
		t.Fatalf("Set on: %v", err)
	}
	if state, err := driver.State(ctx); err != nil || !state {
		t.Fatalf("State after Set on = %v, %v", state, err)
	}
	if err := driver.Set(ctx, false); err != nil {
		t.Fatalf("Set off: %v", err)
	}
	if state, err := driver.State(ctx); err != nil || state {
		t.Fatalf("State after Set off = %v, %v", state, err)
	}
}

// A bare host with no scheme is the normal way to write -plug-host.
func TestTasmotaDriverRejectsAnUnreachableHost(t *testing.T) {
	driver := NewTasmotaDriver("127.0.0.1:1")
	if _, err := driver.Open(context.Background()); err == nil {
		t.Error("Open should fail against a closed port")
	}
}
