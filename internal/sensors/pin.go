package sensors

import (
	"fmt"
	"strconv"
	"strings"

	"periph.io/x/conn/v3/gpio"
	"periph.io/x/conn/v3/gpio/gpioreg"
	"periph.io/x/host/v3/gpioioctl"
)

// ChipLineSeparator marks a pin named as a GPIO chip and a line offset on it,
// for example "gpiochip0:269".
const ChipLineSeparator = ":"

// resolvePin finds a GPIO pin by name.
//
// Two spellings are accepted, and which one works depends on the board:
//
//   - "gpiochip0:269" addresses line 269 of that chip through the kernel's
//     GPIO character device, bypassing the registry entirely.
//   - anything else is looked up in periph's registry, which is where names
//     like "GPIO4" on a Raspberry Pi come from.
//
// The explicit form exists because the registry is not always usable. periph
// registers a pin under the same name from both the character device and the
// deprecated sysfs interface, and the registry keeps whichever registered
// last -- in practice sysfs. The two are not interchangeable:
//
//   - the character device needs access to /dev/gpiochipN, granted once by a
//     udev rule that survives a reboot;
//   - sysfs needs each pin's attributes chowned as it is exported, and the
//     udev event that would do that does not fire on every kernel. On the
//     Allwinner H618 it does not, so an exported pin's value file stays
//     root-owned however the rule is written.
//
// The character device cannot simply be preferred automatically, because a
// board whose device tree names no lines -- which is most of them outside the
// Raspberry Pi -- gives every line an empty name, so there is nothing to look
// one up by. Only the line number identifies it, and periph exposes no way to
// map a registry name onto a chip and offset. Hence naming the chip.
func resolvePin(name string) gpio.PinIO {
	if chip, line, ok := parseChipLine(name); ok {
		for _, c := range gpioioctl.Chips {
			if c.Name() == chip {
				// Returns nil for an out-of-range line, which the
				// caller reports as an unknown pin.
				if l := c.ByNumber(line); l != nil {
					return l
				}
			}
		}
		return nil
	}
	return gpioreg.ByName(name)
}

// parseChipLine splits "gpiochip0:269" into its chip and line. It is
// deliberately strict: a name that merely contains a colon is not a chip
// reference, and silently treating it as one would turn a typo into a pin on
// the wrong line.
func parseChipLine(name string) (chip string, line int, ok bool) {
	chip, rest, found := strings.Cut(name, ChipLineSeparator)
	if !found || !strings.HasPrefix(chip, "gpiochip") {
		return "", 0, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 {
		return "", 0, false
	}
	return chip, n, true
}

// DescribePin names a pin for a human, falling back to the configured string
// when the pin could not be resolved at all.
func DescribePin(p gpio.PinIO, configured string) string {
	if p == nil {
		return configured
	}
	if name := p.Name(); name != "" {
		return name
	}
	// A line the kernel never named has no name of its own, so the only
	// useful thing to show is how it was asked for.
	return fmt.Sprintf("%s (unnamed line)", configured)
}
