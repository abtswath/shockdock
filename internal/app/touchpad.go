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
	radius := t.Radius / 2
	buttonRect(p, t, rect, state.Pressed(ds4.Touchpad), radius)
	colors := [2]ui.Color{t.Accent, t.Warning}
	position := func(point ds4.TouchPoint) (float32, float32) {
		x := rect.X + float32(point.X)/float32(ds4.TouchpadWidth-1)*rect.W
		y := rect.Y + float32(point.Y)/float32(ds4.TouchpadHeight-1)*rect.H
		return x, y
	}
	p.Clip(rect, radius, func() {
		texture := new(ui.Path)
		for y := rect.Y + t.Space(1.5); y < rect.Y+rect.H-t.Space(1.5); y += t.Space(0.75) {
			for x := rect.X + t.Space(1.5); x < rect.X+rect.W-t.Space(1.5); x += t.Space(0.75) {
				texture.Circle(x, y, t.Space(0.125))
			}
		}
		p.FillPath(texture, t.TextMuted.Alpha(0.3))

		for i, trail := range a.touchTrails {
			for j := 1; j < len(trail); j++ {
				alpha := 1 - float32(now.Sub(trail[j].at))/float32(touchTrailDuration)
				if alpha <= 0 {
					continue
				}
				x1, y1 := position(trail[j-1].TouchPoint)
				x2, y2 := position(trail[j].TouchPoint)
				path := new(ui.Path).MoveTo(x1, y1).LineTo(x2, y2)
				p.StrokePath(path, t.Space(0.625), colors[i].Alpha(alpha*0.45))
			}
		}
		for i, point := range state.Touches {
			if !point.Active {
				continue
			}
			x, y := position(point)
			circle := new(ui.Path).Circle(x, y, t.Space(2.25))
			p.FillPath(circle, colors[i].Alpha(0.3))
			p.StrokePath(circle, t.Space(0.375), colors[i].Alpha(0.7))
		}
	})
}
