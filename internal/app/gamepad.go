package app

import (
	"time"

	"shockdock/pkg/ds4"

	"github.com/egoist/mygo/ui"
)

func (a *App) gamepad(c *ui.Context) {
	t := c.Theme()
	now := c.Now()
	if a.pruneTouchTrails(now) {
		c.After(time.Second / 60)
	}
	Card(c, "", func() {
		state := a.state.Input
		ui.Box(c).WidthPercent(100).Grow(1).MinHeight(t.Space(35)).
			Label("实时手柄按键状态").Draw(func(p *ui.Painter, r ui.Rect) {
			a.drawController(p, t, r, state, now)
		})
	}).WidthPercent(100).MinHeight(t.Space(45))
}

const controllerOutline = "M83 43 C97 33 124 36 139 39 C170 35 201 32 228 32 " +
	"C259 32 287 35 316 39 C332 34 363 34 377 43 " +
	"C396 69 412 108 422 144 C431 175 438 204 416 220 " +
	"C402 231 384 234 369 223 L330 181 C321 171 305 172 293 175 " +
	"L157 175 C144 172 128 171 119 182 L86 221 C75 233 57 234 41 223 " +
	"C20 208 24 182 32 151 C44 109 62 69 83 43 Z"

const controllerSeams = "M29 165 C24 191 34 213 55 219 C76 228 96 204 120 176 " +
	"M424 165 C432 193 420 215 400 221 C379 230 357 206 330 177 " +
	"M83 43 C77 57 102 62 129 55 M321 54 C345 62 382 57 377 43 " +
	"M138 39 C145 53 151 56 164 55 L289 55 C303 56 311 49 318 39"

const playstationLogo = "M8.984 2.596v17.547l3.915 1.261V6.688c0-.69.304-1.151.794-.991.636.18.76.814.76 1.505v5.875c2.441 1.193 4.362-.002 4.362-3.152 0-3.237-1.126-4.675-4.438-5.827-1.307-.448-3.728-1.186-5.39-1.502z" +
	"m4.656 16.241l6.296-2.275c.715-.258.826-.625.246-.818-.586-.192-1.637-.139-2.357.123l-4.205 1.5V14.98l.24-.085s1.201-.42 2.913-.615c1.696-.18 3.785.03 5.437.661 1.848.601 2.04 1.472 1.576 2.072-.465.6-1.622 1.036-1.622 1.036l-8.544 3.107V18.86z" +
	"M1.807 18.6c-1.9-.545-2.214-1.668-1.352-2.32.801-.586 2.16-1.052 2.16-1.052l5.615-2.013v2.313L4.205 17c-.705.271-.825.632-.239.826.586.195 1.637.15 2.343-.12L8.247 17v2.074c-.12.03-.256.044-.39.073-1.939.331-3.996.196-6.038-.479z"

const controllerTrigger = "M89 34 C91 4 126 2 132 31 L130 45 L91 45 Z"
const controllerBumper = "M83 36 C98 24 124 26 136 38 L138 49 C124 59 94 59 80 48 Z"

var controllerTouchpad = ui.Rect{X: 164, Y: 59, W: 132, H: 132 * ds4.TouchpadHeight / float32(ds4.TouchpadWidth)}

type controllerDrawing struct {
	outline, seams, logo, trigger, bumper, lightbar *ui.Path
	buttonWells                                     [2]*ui.Path
	directions                                      [4]*ui.Path
	faceButtons                                     [4]faceDrawing
	stickBases, stickRings                          [2]*ui.Path
	stickCap, stickCapRing                          *ui.Path
	touch                                           touchDrawing
	stickPlots                                      [2]stickPlot
}

func (d *controllerDrawing) init() {
	d.outline = ui.MustParsePath(controllerOutline)
	d.seams = ui.MustParsePath(controllerSeams)
	d.logo = ui.MustParsePath(playstationLogo)
	d.trigger = ui.MustParsePath(controllerTrigger)
	d.bumper = ui.MustParsePath(controllerBumper)
	d.lightbar = new(ui.Path).MoveTo(160, 44).LineTo(228, 37).LineTo(296, 44).
		LineTo(291, 48).LineTo(165, 48).Close()
	for i, x := range [2]float32{107, 351} {
		d.buttonWells[i] = new(ui.Path).Circle(x, 122, 40)
	}
	for i, point := range [4]ui.Point{{X: 107, Y: 101}, {X: 128, Y: 122}, {X: 107, Y: 143}, {X: 86, Y: 122}} {
		d.directions[i] = directionPath(point.X, point.Y, i)
	}
	d.faceButtons[0] = newFaceDrawing(351, 97, ds4.Triangle, "#26A58B")
	d.faceButtons[1] = newFaceDrawing(376, 122, ds4.Circle, "#EC6882")
	d.faceButtons[2] = newFaceDrawing(351, 147, ds4.Cross, "#4E8BDB")
	d.faceButtons[3] = newFaceDrawing(326, 122, ds4.Square, "#BD7DB2")
	for i, x := range [2]float32{168, 288} {
		d.stickBases[i] = new(ui.Path).Circle(x, 172, 34)
		d.stickRings[i] = new(ui.Path).Circle(x, 175, 28)
	}
	d.stickCap = new(ui.Path).Circle(0, 0, 22)
	d.stickCapRing = new(ui.Path).Circle(0, 0, 17)
}

func (a *App) drawController(p *ui.Painter, t *ui.Theme, r ui.Rect, state ds4.InputState, now time.Time) {
	d := &a.drawing
	if d.outline == nil {
		d.init()
	}
	scale := min(r.W/456, r.H/244)
	x := r.X + (r.W-456*scale)/2
	y := r.Y + (r.H-244*scale)/2
	p.Transform(ui.Scaling(scale, scale).Then(ui.Translation(x, y)), 0, 0, func() {
		outline := t.Text.Alpha(0.75)
		stroke := t.Space(0.3)
		p.FillPath(d.outline, t.SurfaceHover)
		p.StrokePath(d.outline, stroke, outline)
		p.StrokePath(d.seams, stroke, outline)

		shoulder(p, t, d.trigger, false, state.LeftTrigger)
		shoulder(p, t, d.bumper, state.Pressed(ds4.L1), 0)
		p.Transform(ui.Scaling(-1, 1).Then(ui.Translation(456, 0)), 0, 0, func() {
			shoulder(p, t, d.trigger, false, state.RightTrigger)
			shoulder(p, t, d.bumper, state.Pressed(ds4.R1), 0)
		})
		leftColor, rightColor := t.TextMuted, t.TextMuted
		if state.LeftTrigger > 0.6 {
			leftColor = t.AccentText
		}
		if state.RightTrigger > 0.6 {
			rightColor = t.AccentText
		}
		centeredText(p, 111, 20, "L2", t.Rem(0.55), leftColor)
		centeredText(p, 345, 20, "R2", t.Rem(0.55), rightColor)
		centeredText(p, 109, 43, "L1", t.Rem(0.55), buttonTextColor(t, state.Pressed(ds4.L1)))
		centeredText(p, 347, 43, "R1", t.Rem(0.55), buttonTextColor(t, state.Pressed(ds4.R1)))

		light := t.TextMuted
		if state.Valid {
			light = t.Success
		}
		p.FillPath(d.lightbar, light)

		touch := controllerTouchpad
		a.drawTouchpad(p, t, touch, state, now)

		buttonRect(p, t, ui.Rect{X: 145, Y: 76, W: 13, H: 25}, state.Pressed(ds4.Share), t.Radius)
		centeredText(p, 151.5, 69, "SHARE", t.Rem(0.48), t.TextMuted)
		buttonRect(p, t, ui.Rect{X: 302, Y: 76, W: 13, H: 25}, state.Pressed(ds4.Options), t.Radius)
		labelWidth, labelHeight := p.MeasureText(0, ui.Span{Text: "OPTIONS", Size: t.Rem(0.48)})
		labelX := max(touch.X+touch.W+t.Space(1), 308.5-labelWidth/2)
		p.Text(labelX, 69-labelHeight/2, "OPTIONS", t.Rem(0.48), t.TextMuted)

		for _, circle := range d.buttonWells {
			p.FillPath(circle, t.SurfacePressed)
			p.StrokePath(circle, stroke, outline)
		}
		for i, button := range [4]ds4.Button{ds4.Up, ds4.Right, ds4.Down, ds4.Left} {
			directionButton(p, t, d.directions[i], state.Pressed(button))
		}
		for _, face := range d.faceButtons {
			face.draw(p, t, state.Pressed(face.button))
		}

		d.drawStick(p, t, 0, 168, state.LeftStick, state.Pressed(ds4.L3))
		d.drawStick(p, t, 1, 288, state.RightStick, state.Pressed(ds4.R3))
		ps := ui.Rect{X: 218, Y: 154, W: 21, H: 19}
		buttonRect(p, t, ps, state.Pressed(ds4.PS), ps.H/2)
		size := min(t.Space(3.5), ps.H-t.Space(1))
		logoScale := size / 24
		logoX, logoY := ps.X+(ps.W-size)/2, ps.Y+(ps.H-size)/2
		p.Transform(ui.Scaling(logoScale, logoScale).Then(ui.Translation(logoX, logoY)), 0, 0, func() {
			p.FillPath(d.logo, buttonTextColor(t, state.Pressed(ds4.PS)))
		})
	})
}

func buttonRect(p *ui.Painter, t *ui.Theme, rect ui.Rect, pressed bool, radius float32) {
	background, border := t.SurfaceHover, t.Text.Alpha(0.75)
	if pressed {
		background = t.Accent
		border = background
	}
	p.Fill(rect, background, radius)
	p.Stroke(rect, border, radius, t.Space(0.375))
}

func buttonTextColor(t *ui.Theme, pressed bool) ui.Color {
	if pressed {
		return t.AccentText
	}
	return t.TextMuted
}

func centeredText(p *ui.Painter, x, y float32, text string, size float32, color ui.Color) {
	w, h := p.MeasureText(0, ui.Span{Text: text, Size: size})
	p.Text(x-w/2, y-h/2, text, size, color)
}

func shoulder(p *ui.Painter, t *ui.Theme, path *ui.Path, pressed bool, value float64) {
	fill := t.SurfaceHover
	if pressed {
		fill = t.Accent
	}
	p.FillPath(path, fill)
	if value > 0 {
		height := 19 * float32(min(max(value, 0), 1))
		p.Clip(ui.Rect{X: 89, Y: 30 - height, W: 44, H: height}, 0, func() {
			p.FillPath(path, t.Accent)
		})
	}
	p.StrokePath(path, t.Space(0.3), t.Text.Alpha(0.75))
}

func directionPath(x, y float32, direction int) *ui.Path {
	rotate := func(px, py float32) (float32, float32) {
		switch direction {
		case 1:
			return x - py, y + px
		case 2:
			return x - px, y - py
		case 3:
			return x + py, y - px
		default:
			return x + px, y + py
		}
	}
	points := [][2]float32{{-9, -8}, {-6, -11}, {6, -11}, {9, -8}, {7, 5}, {0, 11}, {-7, 5}}
	path := new(ui.Path)
	for i, point := range points {
		px, py := rotate(point[0], point[1])
		if i == 0 {
			path.MoveTo(px, py)
		} else {
			path.LineTo(px, py)
		}
	}
	return path.Close()
}

func directionButton(p *ui.Painter, t *ui.Theme, path *ui.Path, pressed bool) {
	fill := t.SurfaceHover
	if pressed {
		fill = t.Accent
	}
	p.FillPath(path, fill)
	p.StrokePath(path, t.Space(0.3), t.Text.Alpha(0.75))
}

type faceDrawing struct {
	button             ds4.Button
	color              ui.Color
	base, ring, symbol *ui.Path
}

func newFaceDrawing(x, y float32, button ds4.Button, color string) faceDrawing {
	path := new(ui.Path)
	switch button {
	case ds4.Triangle:
		path.MoveTo(x, y-6).LineTo(x-6, y+4.5).LineTo(x+6, y+4.5).Close()
	case ds4.Circle:
		path.Circle(x, y, 6)
	case ds4.Cross:
		path.MoveTo(x-4.5, y-4.5).LineTo(x+4.5, y+4.5).MoveTo(x+4.5, y-4.5).LineTo(x-4.5, y+4.5)
	case ds4.Square:
		path.MoveTo(x-5, y-5).LineTo(x+5, y-5).LineTo(x+5, y+5).LineTo(x-5, y+5).Close()
	}
	return faceDrawing{
		button: button,
		color:  ui.Hex(color),
		base:   new(ui.Path).Circle(x, y, 12),
		ring:   new(ui.Path).Circle(x, y, 9.5),
		symbol: path,
	}
}

func (d faceDrawing) draw(p *ui.Painter, t *ui.Theme, pressed bool) {
	fill := t.SurfaceHover
	if pressed {
		fill = fill.Mix(d.color, 0.4)
	}
	p.FillPath(d.base, fill)
	p.StrokePath(d.base, t.Space(0.3), t.Text.Alpha(0.75))
	p.StrokePath(d.ring, t.Space(0.2), t.TextMuted)
	p.StrokePath(d.symbol, t.Space(0.45), d.color)
}

func (d *controllerDrawing) drawStick(p *ui.Painter, t *ui.Theme, index int, x float32, stick ds4.Stick, pressed bool) {
	outline := t.Text.Alpha(0.75)
	base := d.stickBases[index]
	p.FillPath(base, t.SurfacePressed)
	p.StrokePath(base, t.Space(0.3), outline)
	p.StrokePath(d.stickRings[index], t.Space(0.3), outline)

	x += float32(stick.X) * 6
	y := 179 + float32(stick.Y)*6
	fill := t.SurfaceHover
	if pressed {
		fill = t.Accent
	}
	p.Transform(ui.Translation(x, y), 0, 0, func() {
		p.FillPath(d.stickCap, fill)
		p.StrokePath(d.stickCap, t.Space(0.3), outline)
		p.StrokePath(d.stickCapRing, t.Space(0.3), outline)
	})
}
