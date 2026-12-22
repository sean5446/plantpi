package main

import (
	"fmt"
	"time"
)

// airStaleAfter is how long a failed air sensor keeps showing its last
// reading before the page gives up and shows a dash.
//
// The AM2302 misses roughly 4 % of reads and has never been dark for more
// than three consecutive minutes in practice, so a value a minute or two
// old is the truth about the room and blanking it is the wrong answer.
// Ten minutes is past any plausible run of bad luck: by then the sensor is
// not merely unreliable, it is gone, and a stale number would mislead.
const airStaleAfter = 10 * time.Minute

// readingView is one sensor value as the dashboard should present it: the
// current reading, the last good one marked as old, or nothing at all.
type readingView struct {
	Text    string // the formatted value, or a dash
	Stale   bool   // true when this is a remembered reading, not a fresh one
	Ago     string // how old, for the stale case
	Present bool   // false when there is nothing to show
}

// airReading decides what to print for a value that comes from the air
// sensor. A fresh reading prints plainly; a recent one survives a failed
// poll marked as old; anything older, or a sensor that has never answered,
// prints a dash.
func airReading(ok bool, lastGood *time.Time, value float64, unit string, decimals int) readingView {
	text := fmt.Sprintf("%.*f %s", decimals, value, unit)
	switch {
	case ok:
		return readingView{Text: text, Present: true}
	case lastGood == nil:
		// Never read. There is no number to remember.
		return readingView{Text: "\u2014"}
	default:
		age := time.Since(*lastGood)
		if age > airStaleAfter {
			return readingView{Text: "\u2014"}
		}
		return readingView{Text: text, Stale: true, Ago: humanAge(age), Present: true}
	}
}

// humanAge is a short "how long ago", rounded the way a person would say it.
func humanAge(age time.Duration) string {
	switch {
	case age < time.Minute:
		return "just now"
	case age < 2*time.Minute:
		return "1 min ago"
	default:
		return fmt.Sprintf("%d min ago", int(age.Minutes()))
	}
}
