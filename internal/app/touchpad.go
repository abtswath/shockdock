package app

import (
	"time"

	"shockdock/pkg/ds4"

	"github.com/egoist/mygo/ui"
)

const touchTrailDuration = 600 * time.Millisecond

type touchSample struct {
	ds4.TouchPoint
	at time.Time
}

type touchDrawing struct {
	rect           ui.Rect
	space          float32
	texture, point *ui.Path
}

func (d *touchDrawing) prepare(rect ui.Rect, t *ui.Theme) {
	space := t.Space(1)
	if d.texture != nil && d.space == space && d.rect == rect {
		return
	}

	d.rect, d.space = rect, space
	d.point = new(ui.Path).Circle(0, 0, t.Space(2.25))
	d.texture = new(ui.Path)
	margin, step, radius := t.Space(1.5), t.Space(0.75), t.Space(0.125)
	for y := rect.Y + margin; y < rect.Y+rect.H-margin; y += step {
		for x := rect.X + margin; x < rect.X+rect.W-margin; x += step {
			d.texture.Circle(x, y, radius)
		}
	}
}

func (a *App) updateTouchTrails(snapshot ControllerSnapshot, now time.Time) {
	if snapshot.Selected != a.state.Selected || !snapshot.Connected {
		a.touchTrails = [2][]touchSample{}
	}
	if !snapshot.Connected {
		return
	}
	for i, point := range snapshot.Input.Touches {
		if !point.Active {
			continue
		}
		previous := a.state.Input.Touches[i]
		if !previous.Active || previous.ID != point.ID {
			a.touchTrails[i] = nil
		}
		trail := a.touchTrails[i]
		if len(trail) > 0 && trail[len(trail)-1].TouchPoint == point {
			continue
		}
		trail = append(trail, touchSample{TouchPoint: point, at: now})
		if len(trail) > 64 {
			trail = trail[len(trail)-64:]
		}
		a.touchTrails[i] = trail
	}
	a.pruneTouchTrails(now)
}

func (a *App) pruneTouchTrails(now time.Time) bool {
	active := false
	for i, trail := range a.touchTrails {
		for len(trail) > 0 && now.Sub(trail[0].at) >= touchTrailDuration {
			trail = trail[1:]
		}
		a.touchTrails[i] = trail
		active = active || len(trail) > 0
	}
	return active
}

func (a *App) drawTouchpad(p *ui.Painter, t *ui.Theme, rect ui.Rect, state ds4.InputState, now time.Time) {
	d := &a.drawing.touch
	d.prepare(rect, t)
	radius := t.Radius / 2
	buttonRect(p, t, rect, state.Pressed(ds4.Touchpad), radius)
	colors := [2]ui.Color{t.Accent, t.Warning}
	position := func(point ds4.TouchPoint) (float32, float32) {
		x := rect.X + float32(point.X)/float32(ds4.TouchpadWidth-1)*rect.W
		y := rect.Y + float32(point.Y)/float32(ds4.TouchpadHeight-1)*rect.H
		return x, y
	}
	p.Clip(rect, radius, func() {
		p.FillPath(d.texture, t.TextMuted.Alpha(0.3))

		for i, trail := range a.touchTrails {
			for j := 1; j < len(trail); j++ {
				alpha := 1 - float32(now.Sub(trail[j].at))/float32(touchTrailDuration)
				if alpha <= 0 {
					continue
				}
				x1, y1 := position(trail[j-1].TouchPoint)
				x2, y2 := position(trail[j].TouchPoint)
				points := [2][2]float32{{x1, y1}, {x2, y2}}
				p.StrokePolyline(points[:], t.Space(0.625), colors[i].Alpha(alpha*0.45))
			}
		}
		for i, point := range state.Touches {
			if !point.Active {
				continue
			}
			x, y := position(point)
			p.Transform(ui.Translation(x, y), 0, 0, func() {
				p.FillPath(d.point, colors[i].Alpha(0.3))
				p.StrokePath(d.point, t.Space(0.375), colors[i].Alpha(0.7))
			})
		}
	})
}
