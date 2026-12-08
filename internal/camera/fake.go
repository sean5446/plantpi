package camera

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"sync/atomic"
	"time"
)

// Fake draws a synthetic plant scene instead of using hardware. Demo mode and
// the tests both run on it, so the Camera tab can be previewed on a laptop with
// no camera module and the handler tests never shell out.
//
// The scene changes with the clock — the plant grows, the sun crosses the sky
// and the light warms and cools — so a demo timelapse genuinely animates rather
// than repeating one still.
type Fake struct {
	Width  int
	Height int
	// GrowthCycle is how long the plant takes to grow from seedling to full
	// height before starting again. Short by default so a demo session shows
	// visible motion within a couple of minutes.
	GrowthCycle time.Duration
	// Now is overridable so tests get deterministic frames.
	Now func() time.Time

	captures atomic.Int64
}

func NewFake() *Fake {
	return &Fake{Width: 480, Height: 360, GrowthCycle: 2 * time.Minute, Now: time.Now}
}

func (f *Fake) Describe() string { return "simulated camera (demo mode)" }

// Captures counts how many stills have been drawn, which lets tests assert that
// the live-view throttle is actually preventing captures.
func (f *Fake) Captures() int64 { return f.captures.Load() }

func (f *Fake) Capture(ctx context.Context, dest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.captures.Add(1)

	now := time.Now
	if f.Now != nil {
		now = f.Now
	}
	img := f.draw(now())

	file, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := jpeg.Encode(file, img, &jpeg.Options{Quality: 80}); err != nil {
		return err
	}
	return file.Close()
}

func (f *Fake) draw(at time.Time) image.Image {
	width, height := f.Width, f.Height
	if width <= 0 {
		width = 480
	}
	if height <= 0 {
		height = 360
	}
	cycle := f.GrowthCycle
	if cycle <= 0 {
		cycle = 2 * time.Minute
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))

	// Daylight follows the wall clock, matching the simulated light sensor.
	hour := float64(at.Hour()) + float64(at.Minute())/60
	daylight := math.Max(0, math.Sin((hour-6)/12*math.Pi))
	growth := float64(at.UnixNano()%int64(cycle)) / float64(cycle)

	soilTop := height * 3 / 4
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if y < soilTop {
				img.Set(x, y, skyColor(float64(y)/float64(soilTop), daylight))
			} else {
				img.Set(x, y, soilColor(float64(y-soilTop)/float64(height-soilTop), daylight))
			}
		}
	}

	// The sun tracks across the sky through the day; at night it is a pale moon.
	sunX := int(float64(width) * math.Mod(hour/24+0.25, 1))
	sunY := int(float64(soilTop) * (0.75 - 0.5*daylight))
	sun := color.RGBA{R: 255, G: 238, B: 170, A: 255}
	if daylight < 0.05 {
		sun = color.RGBA{R: 215, G: 220, B: 235, A: 255}
	}
	fillDisc(img, sunX, sunY, 16, sun)

	// Pot.
	potWidth := width / 5
	potTop := soilTop - height/14
	fillRect(img, (width-potWidth)/2, potTop, potWidth, height-potTop, color.RGBA{R: 150, G: 85, B: 60, A: 255})

	// Stem and leaves. Height, leaf count and sway all follow the growth phase.
	stemHeight := int(float64(soilTop) * (0.12 + 0.62*growth))
	stemX := width / 2
	leaf := color.RGBA{R: uint8(40 + 60*daylight), G: uint8(120 + 90*daylight), B: 55, A: 255}
	for y := 0; y < stemHeight; y++ {
		sway := int(6 * float64(y) / float64(stemHeight) * math.Sin(float64(at.Unix())/7))
		fillRect(img, stemX+sway-2, potTop-y, 4, 1, leaf)
	}
	for i := 1; i <= 5; i++ {
		frac := float64(i) / 6
		if frac > growth+0.15 {
			break
		}
		y := potTop - int(float64(stemHeight)*frac)
		radius := int(float64(width) * 0.055 * (1 - frac*0.4))
		side := 1
		if i%2 == 0 {
			side = -1
		}
		fillDisc(img, stemX+side*(radius+4), y, radius, leaf)
	}
	return img
}

func skyColor(depth, daylight float64) color.RGBA {
	night := color.RGBA{R: 18, G: 22, B: 45, A: 255}
	day := color.RGBA{R: uint8(120 - 60*depth), G: uint8(175 - 50*depth), B: 235, A: 255}
	return blend(night, day, daylight)
}

func soilColor(depth, daylight float64) color.RGBA {
	dark := color.RGBA{R: 38, G: 28, B: 22, A: 255}
	lit := color.RGBA{R: uint8(95 - 30*depth), G: uint8(70 - 22*depth), B: uint8(52 - 16*depth), A: 255}
	return blend(dark, lit, 0.35+0.65*daylight)
}

func blend(a, b color.RGBA, t float64) color.RGBA {
	t = math.Min(1, math.Max(0, t))
	mix := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t) }
	return color.RGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: 255}
}

func fillRect(img *image.RGBA, x, y, w, h int, c color.RGBA) {
	for dy := 0; dy < h; dy++ {
		for dx := 0; dx < w; dx++ {
			img.Set(x+dx, y+dy, c)
		}
	}
}

func fillDisc(img *image.RGBA, cx, cy, r int, c color.RGBA) {
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			if dx*dx+dy*dy <= r*r {
				img.Set(cx+dx, cy+dy, c)
			}
		}
	}
}
