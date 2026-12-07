package sensors

import (
	"encoding/binary"
	"fmt"
	"time"

	"periph.io/x/conn/v3/i2c"
)

const (
	AS7343Addr   = 0x39
	as7343PartID = 0x81

	asRegEnable  = 0x80
	asRegATIME   = 0x81
	asRegStatus2 = 0x90
	asRegStatus  = 0x93
	asRegAStatus = 0x94
	asRegData0   = 0x95
	asRegCFG0    = 0xBF
	asRegCFG1    = 0xC6
	asRegCFG20   = 0xD6
	asRegASTEP   = 0xD4
	asRegLED     = 0xCD
	asRegControl = 0xFA
	asRegID      = 0x5A
	asRegGPIO    = 0x6B
)

// AS7343ChannelNames follows the 18-channel auto-SMUX order in Adafruit's
// CircuitPython driver.
var AS7343ChannelNames = []string{
	"FZ 450nm", "FY 555nm", "FXL 600nm", "NIR 855nm",
	"VIS TL 0", "VIS BR 0", "F2 425nm", "F3 475nm",
	"F4 515nm", "F6 640nm", "VIS TL 1", "VIS BR 1",
	"F1 405nm", "F7 690nm", "F8 745nm", "F5 550nm",
	"VIS TL 2", "VIS BR 2",
}

type AS7343 struct {
	dev *i2cDevice
}

// setBank switches between register bank 0 (0x80+) and bank 1 (0x58-0x7F).
// CFG0 is readable in both banks.
func (a *AS7343) setBank(bank1 bool) error {
	cfg, err := a.dev.read8(asRegCFG0)
	if err != nil {
		return err
	}
	if bank1 {
		cfg |= 1 << 4
	} else {
		cfg &^= 1 << 4
	}
	return a.dev.write8(asRegCFG0, cfg)
}

func NewAS7343(bus i2c.Bus) (*AS7343, error) {
	a := &AS7343{dev: &i2cDevice{bus: bus, addr: AS7343Addr}}

	if err := a.setBank(true); err != nil {
		return nil, fmt.Errorf("selecting AS7343 bank 1: %w", err)
	}
	id, err := a.dev.read8(asRegID)
	if err != nil {
		return nil, fmt.Errorf("reading AS7343 part ID: %w", err)
	}
	_ = a.setBank(false)
	if id != as7343PartID {
		return nil, fmt.Errorf("AS7343 part ID 0x%02X, want 0x%02X", id, as7343PartID)
	}

	// Software reset, then wait for the device to answer again.
	if err := a.dev.write8(asRegControl, 0x08); err != nil {
		return nil, fmt.Errorf("resetting AS7343: %w", err)
	}
	time.Sleep(200 * time.Millisecond)
	var ready bool
	for attempt := 0; attempt < 20; attempt++ {
		if _, err := a.dev.read8(asRegEnable); err == nil {
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		return nil, fmt.Errorf("AS7343 did not respond after reset")
	}

	enable, err := a.dev.read8(asRegEnable)
	if err != nil {
		return nil, err
	}
	enable |= 0x01 // PON: power on
	if err := a.dev.write8(asRegEnable, enable); err != nil {
		return nil, err
	}

	cfg1, err := a.dev.read8(asRegCFG1)
	if err != nil {
		return nil, err
	}
	cfg1 = (cfg1 &^ 0x1F) | 9 // AGAIN: 256x
	if err := a.dev.write8(asRegCFG1, cfg1); err != nil {
		return nil, err
	}

	// ATIME=29, ASTEP=599 gives about 50 ms of integration.
	if err := a.dev.write8(asRegATIME, 29); err != nil {
		return nil, err
	}
	if err := a.dev.write16(asRegASTEP, 599); err != nil {
		return nil, err
	}

	cfg20, err := a.dev.read8(asRegCFG20)
	if err != nil {
		return nil, err
	}
	cfg20 = (cfg20 &^ (0x03 << 5)) | (0x03 << 5) // auto-SMUX: all 18 channels
	if err := a.dev.write8(asRegCFG20, cfg20); err != nil {
		return nil, err
	}

	// Bank 1: leave GPIO in output mode.
	if err := a.setBank(true); err != nil {
		return nil, err
	}
	gpio, err := a.dev.read8(asRegGPIO)
	if err != nil {
		return nil, err
	}
	gpio &^= 1 << 2
	if err := a.dev.write8(asRegGPIO, gpio); err != nil {
		return nil, err
	}
	if err := a.setBank(false); err != nil {
		return nil, err
	}

	led, err := a.dev.read8(asRegLED)
	if err != nil {
		return nil, err
	}
	led &^= 1 << 7 // LED off; we are reading ambient/reflected light only
	if err := a.dev.write8(asRegLED, led); err != nil {
		return nil, err
	}

	return a, nil
}

// Read performs one spectral measurement and returns all 18 channel counts.
func (a *AS7343) Read() ([]uint16, error) {
	enable, err := a.dev.read8(asRegEnable)
	if err != nil {
		return nil, err
	}
	enable &^= 0x02 // stop any in-progress measurement
	if err := a.dev.write8(asRegEnable, enable); err != nil {
		return nil, err
	}

	status, err := a.dev.read8(asRegStatus)
	if err != nil {
		return nil, err
	}
	if err := a.dev.write8(asRegStatus, status); err != nil { // write-to-clear
		return nil, err
	}
	if _, err := a.dev.read8(asRegAStatus); err != nil { // discard stale latch
		return nil, err
	}

	enable |= 0x02 // start measurement
	if err := a.dev.write8(asRegEnable, enable); err != nil {
		return nil, err
	}

	deadline := time.Now().Add(time.Second)
	for {
		status2, err := a.dev.read8(asRegStatus2)
		if err != nil {
			return nil, err
		}
		if status2&(1<<6) != 0 { // AVALID
			break
		}
		if time.Now().After(deadline) {
			en, _ := a.dev.read8(asRegEnable)
			en &^= 0x02
			_ = a.dev.write8(asRegEnable, en)
			return nil, fmt.Errorf("timed out waiting for AS7343 data")
		}
		time.Sleep(time.Millisecond)
	}

	if _, err := a.dev.read8(asRegAStatus); err != nil { // latch channel data
		return nil, err
	}
	raw, err := a.dev.readBytes(asRegData0, len(AS7343ChannelNames)*2)
	if err != nil {
		return nil, fmt.Errorf("reading AS7343 channels: %w", err)
	}

	enable &^= 0x02
	if err := a.dev.write8(asRegEnable, enable); err != nil {
		return nil, err
	}

	channels := make([]uint16, len(AS7343ChannelNames))
	for i := range channels {
		channels[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	return channels, nil
}
