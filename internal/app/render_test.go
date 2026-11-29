package app

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"shockdock/pkg/ds4"

	"github.com/egoist/mygo/ui"
)

func TestBatteryPixelGaps(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			a := &App{state: ControllerSnapshot{
				Connected: true,
				Input:     ds4.InputState{BatteryKnown: true, BatteryPercent: 100},
			}}
			img := ui.Render(func(c *ui.Context) {
				c.SetTheme(ui.LightTheme())
				ui.Column(c).Padding(12.3).Children(func() {
					a.battery(c)
				})
			}, 100, 50, scale)
			green := func(c color.RGBA) bool {
				return c.R < 80 && c.G > 140 && c.B < 120
			}
			black := func(c color.RGBA) bool {
				return c.R < 50 && c.G < 50 && c.B < 50
			}
			fill := image.Rectangle{Min: img.Bounds().Max, Max: img.Bounds().Min}
			for y := 0; y < img.Bounds().Dy(); y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					if green(img.RGBAAt(x, y)) {
						fill.Min.X = min(fill.Min.X, x)
						fill.Min.Y = min(fill.Min.Y, y)
						fill.Max.X = max(fill.Max.X, x+1)
						fill.Max.Y = max(fill.Max.Y, y+1)
					}
				}
			}
			if fill.Empty() {
				t.Fatal("battery fill was not rendered")
			}
			cx, cy := (fill.Min.X+fill.Max.X)/2, (fill.Min.Y+fill.Max.Y)/2
			bars := 0
			for x := fill.Min.X; x < fill.Max.X; x++ {
				if green(img.RGBAAt(x, cy)) && !green(img.RGBAAt(x-1, cy)) {
					bars++
				}
			}
			if bars != 3 {
				t.Fatalf("rendered %d battery bars, want 3", bars)
			}
			gaps := [4]int{}
			for x := fill.Min.X - 1; x >= 0 && !black(img.RGBAAt(x, cy)); x-- {
				gaps[0]++
			}
			for x := fill.Max.X; x < img.Bounds().Dx() && !black(img.RGBAAt(x, cy)); x++ {
				gaps[1]++
			}
			for y := fill.Min.Y - 1; y >= 0 && !black(img.RGBAAt(cx, y)); y-- {
				gaps[2]++
			}
			for y := fill.Max.Y; y < img.Bounds().Dy() && !black(img.RGBAAt(cx, y)); y++ {
				gaps[3]++
			}
			want := int(math.Round(float64(2 * scale)))
			if gaps != [4]int{want, want, want, want} {
				t.Fatalf("left/right/top/bottom gaps: %v, want %d pixels each", gaps, want)
			}
		})
	}
}

func TestBatterySegments(t *testing.T) {
	for _, test := range []struct {
		percent        int
		charging, full bool
		steady         int
		blink          bool
	}{
		{0, false, false, 0, false},
		{33, false, false, 1, false},
		{34, false, false, 2, false},
		{66, false, false, 2, false},
		{67, false, false, 3, false},
		{0, true, false, 0, true},
		{45, true, false, 1, true},
		{100, true, false, 2, true},
		{100, true, true, 3, false},
	} {
		input := ds4.InputState{BatteryKnown: true, BatteryPercent: test.percent, Charging: test.charging, Full: test.full}
		if steady, blink := batterySegments(true, input); steady != test.steady || blink != test.blink {
			t.Errorf("%+v: got %d steady, blink %v", test, steady, blink)
		}
	}
	if steady, blink := batterySegments(true, ds4.InputState{Charging: true}); steady != 0 || blink {
		t.Fatal("unknown battery should have no lit segments")
	}
}

func TestTriggerForceFillsWhilePressed(t *testing.T) {
	a := &App{}
	previous := -1
	for _, force := range []float64{0.25, 0.5, 1} {
		state := ds4.InputState{Buttons: ds4.L2 | ds4.R2, LeftTrigger: force, RightTrigger: force}
		img := ui.Render(func(c *ui.Context) {
			c.SetTheme(ui.LightTheme())
			ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
				a.drawController(p, c.Theme(), r, state, time.Time{})
			})
		}, 456, 244, 1)
		pixels := 0
		for y := 10; y < 30; y++ {
			for x := 89; x < 133; x++ {
				pixel := img.RGBAAt(x, y)
				if pixel.B > 180 && pixel.R < 100 {
					pixels++
				}
			}
		}
		if pixels <= previous {
			t.Fatalf("force %.2f did not increase the fill: %d pixels, previous %d", force, pixels, previous)
		}
		previous = pixels
	}
}
