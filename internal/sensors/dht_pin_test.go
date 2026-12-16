package sensors

import (
	"errors"
	"testing"
	"time"

	"periph.io/x/conn/v3/gpio"
	"periph.io/x/conn/v3/physic"
)

// fakePin is a gpio.PinIO that records how it was configured and can refuse
// a bias setting, the way periph's sysfs GPIO driver does on a board with no
// bias control.
type fakePin struct {
	noPull bool // reject any pull other than PullNoChange
	pulls  []gpio.Pull
}

func (p *fakePin) String() string   { return "fake" }
func (p *fakePin) Name() string     { return "fake" }
func (p *fakePin) Number() int      { return 0 }
func (p *fakePin) Function() string { return "test" }
func (p *fakePin) Halt() error      { return nil }

func (p *fakePin) In(pull gpio.Pull, edge gpio.Edge) error {
	p.pulls = append(p.pulls, pull)
	if p.noPull && pull != gpio.PullNoChange {
		return errors.New("doesn't support pull-up/pull-down")
	}
	return nil
}

func (p *fakePin) Read() gpio.Level                      { return gpio.Low }
func (p *fakePin) WaitForEdge(time.Duration) bool        { return false }
func (p *fakePin) Pull() gpio.Pull                       { return gpio.PullNoChange }
func (p *fakePin) DefaultPull() gpio.Pull                { return gpio.PullNoChange }
func (p *fakePin) Out(gpio.Level) error                  { return nil }
func (p *fakePin) PWM(gpio.Duty, physic.Frequency) error { return nil }

// A board whose driver can set bias gets the internal pull-up, and nothing
// else changes.
func TestDHTUsesTheInternalPullUpWhenItCan(t *testing.T) {
	pin := &fakePin{}
	d := &DHT{pin: pin, kind: KindAM2302, pull: gpio.PullUp}
	for i := 0; i < 3; i++ {
		if err := d.configureInput(); err != nil {
			t.Fatal(err)
		}
	}
	for _, got := range pin.pulls {
		if got != gpio.PullUp {
			t.Fatalf("configured with %v, want PullUp throughout", got)
		}
	}
}

// periph's sysfs GPIO cannot set bias at all, which is the driver you get on
// an Allwinner board. A DHT needs an external pull-up on the data line
// regardless, so this must not be fatal.
func TestDHTFallsBackWhenBiasIsUnsupported(t *testing.T) {
	pin := &fakePin{noPull: true}
	d := &DHT{pin: pin, kind: KindAM2302, pull: gpio.PullUp}
	if err := d.configureInput(); err != nil {
		t.Fatalf("a board without bias control should still read: %v", err)
	}
	if len(pin.pulls) != 2 || pin.pulls[0] != gpio.PullUp || pin.pulls[1] != gpio.PullNoChange {
		t.Fatalf("pulls = %v, want PullUp then PullNoChange", pin.pulls)
	}
}

// The fallback has to stick. Retrying the pull-up on every reading would mean
// a guaranteed failed syscall per sample for the life of the process.
func TestDHTRemembersTheFallback(t *testing.T) {
	pin := &fakePin{noPull: true}
	d := &DHT{pin: pin, kind: KindAM2302, pull: gpio.PullUp}
	for i := 0; i < 4; i++ {
		if err := d.configureInput(); err != nil {
			t.Fatal(err)
		}
	}
	// One rejected attempt, then four accepted ones: never a second reject.
	if got := len(pin.pulls); got != 5 {
		t.Fatalf("%d configure calls, want 5 (one rejected, four direct)", got)
	}
	for _, got := range pin.pulls[1:] {
		if got != gpio.PullNoChange {
			t.Fatalf("retried %v after falling back", got)
		}
	}
}
