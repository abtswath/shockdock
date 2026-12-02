package app

import (
	"fmt"
	"math"

	"shockdock/pkg/ds4"

	"github.com/egoist/mygo/ui"
)

func (a *App) vibration(c *ui.Context) {
	t := c.Theme()
	strength := a.strength
	Card(c, "振动测试", func() {
		ui.Column(c).WidthPercent(100).Gap(t.Space(4)).Children(func() {
			ui.Row(c).WidthPercent(100).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, "强度").FontSize(t.Rem(0.95))
				ui.Text(c, fmt.Sprintf("%.0f%%", strength)).FontSize(t.Rem(0.95))
			})
			ui.Slider(c, &strength, 0, 100).
				Label("振动强度").
				WidthPercent(100).
				Disabled(!a.ready()).
				OnChange(func() { a.setStrength(strength) })

			ui.Row(c).WidthPercent(100).Gap(t.Space(2)).Children(func() {
				ui.Button(c, "全部").Grow(1).Basis(0).Disabled(!a.ready()).
					OnClick(func() { a.vibrate(true, true) })
				ui.Button(c, "左").Grow(1).Basis(0).Disabled(!a.ready()).
					OnClick(func() { a.vibrate(true, false) })
				ui.Button(c, "右").Grow(1).Basis(0).Disabled(!a.ready()).
					OnClick(func() { a.vibrate(false, true) })
			})
		})
	}).HeightPercent(100)
}

func (a *App) stick(c *ui.Context) {
	t := c.Theme()
	state := a.state
	Card(c, "摇杆状态", func() {
		ui.Row(c).WidthPercent(100).Grow(1).AlignItems(ui.Stretch).Gap(t.Space(4)).Children(func() {
			stickView(c, &a.drawing.stickPlots[0], "左摇杆", state.Input.LeftStick, state.Connected)
			stickView(c, &a.drawing.stickPlots[1], "右摇杆", state.Input.RightStick, state.Connected)
		})
	}).HeightPercent(100)
}

type stickPlot struct {
	rect              ui.Rect
	space             float32
	circle, axes, dot *ui.Path
}

func (plot *stickPlot) prepare(rect ui.Rect, radius, cx, cy float32, t *ui.Theme) {
	space := t.Space(1)
	if plot.circle != nil && plot.rect == rect && plot.space == space {
		return
	}
	plot.rect, plot.space = rect, space
	plot.circle = new(ui.Path).Circle(cx, cy, radius)
	plot.axes = new(ui.Path).
		MoveTo(cx-radius, cy).LineTo(cx+radius, cy).
		MoveTo(cx, cy-radius).LineTo(cx, cy+radius).
		Dash(0, space, t.Space(1.25))
	plot.dot = new(ui.Path).Circle(0, 0, t.Space(1.75))
}

func stickView(c *ui.Context, plot *stickPlot, label string, stick ds4.Stick, connected bool) {
	t := c.Theme()
	ui.Column(c).
		Grow(1).
		Basis(0).
		MinWidth(0).
		Gap(t.Space(1.5)).
		AlignItems(ui.Center).
		Children(func() {
			ui.Box(c).WidthPercent(100).Grow(1).MinHeight(t.Space(22.5)).Label(label + "坐标盘").Draw(func(p *ui.Painter, r ui.Rect) {
				radius := min(r.W, r.H)/2 - t.Space(0.75)
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				plot.prepare(r, radius, cx, cy, t)
				p.StrokePath(plot.circle, t.Space(0.5), t.Border)
				p.StrokePath(plot.axes, t.Space(0.3), t.Border.Alpha(0.6))

				x, y := stick.X, stick.Y
				length := math.Hypot(x, y)
				if length > 1 {
					x /= length
					y /= length
				}
				color := t.Accent
				if !connected {
					color = t.TextMuted
				}
				p.Transform(ui.Translation(cx+float32(x)*(radius-t.Space(2)), cy+float32(y)*(radius-t.Space(2))), 0, 0, func() {
					p.FillPath(plot.dot, color)
				})
			})
			ui.Text(c, label).FontSize(t.Rem(0.85))
			coordinates := "--, --"
			if connected {
				coordinates = fmt.Sprintf("%.2f, %.2f", cleanZero(stick.X), cleanZero(stick.Y))
			}
			ui.Text(c, coordinates).FontSize(t.Rem(0.8)).TextColor(t.TextMuted)
		})
}

func cleanZero(value float64) float64 {
	if math.Abs(value) < 0.005 {
		return 0
	}
	return value
}

func (a *App) footer(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).WidthPercent(100).Height(t.Space(59)).Shrink(0).Gap(t.Space(4)).Children(func() {
		a.stick(c)
		a.vibration(c)
	})
}
