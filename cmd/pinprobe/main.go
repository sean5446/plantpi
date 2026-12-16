// Command pinprobe lists the GPIO pins periph actually registered on this
// board. Throwaway diagnostic: the answer decides what -pin should be.
package main

import (
	"fmt"
	"strings"

	"periph.io/x/conn/v3/gpio/gpioreg"
	"periph.io/x/host/v3"
	"periph.io/x/host/v3/gpioioctl"
)

func main() {
	state, err := host.Init()
	if err != nil {
		fmt.Println("host.Init error:", err)
	}
	fmt.Println("--- loaded drivers ---")
	for _, d := range state.Loaded {
		fmt.Println("  ", d)
	}
	fmt.Println("--- failed drivers ---")
	for _, d := range state.Failed {
		fmt.Printf("   %s: %v\n", d.D, d.Err)
	}

	all := gpioreg.All()
	fmt.Printf("--- %d pins registered ---\n", len(all))
	var names []string
	for _, p := range all {
		names = append(names, p.Name())
	}
	// Print a sample plus anything that looks like our line.
	for i, n := range names {
		if i < 5 || strings.Contains(n, "269") || strings.Contains(n, "13") {
			fmt.Printf("   %s\n", n)
		}
	}
	fmt.Println("--- gpioioctl chips ---")
	for _, chip := range gpioioctl.Chips {
		lines := chip.Lines()
		fmt.Printf("   %s (%s): %d lines\n", chip.Name(), chip.Label(), len(lines))
		for _, l := range lines {
			if l.Number() >= 267 && l.Number() <= 271 {
				fmt.Printf("     number=%d name=%q func=%q\n", l.Number(), l.Name(), l.Function())
			}
		}
		for _, probe := range []string{"GPIO269", "PI13", ""} {
			fmt.Printf("     ByName(%q) -> %v\n", probe, chip.ByName(probe) != nil)
		}
		if l := chip.ByNumber(269); l != nil {
			fmt.Printf("     ByNumber(269) -> name=%q\n", l.Name())
		} else {
			fmt.Println("     ByNumber(269) -> nil")
		}
	}

	fmt.Println("--- lookups ---")
	for _, want := range []string{"GPIO269", "PI13", "269", "gpiochip0-269"} {
		if p := gpioreg.ByName(want); p != nil {
			fmt.Printf("   %-14s FOUND as %s\n", want, p.Name())
		} else {
			fmt.Printf("   %-14s not registered\n", want)
		}
	}
}
