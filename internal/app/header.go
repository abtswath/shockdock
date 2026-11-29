package app

import (
	"crypto/sha256"
	"fmt"
	"math"
	"time"

	"shockdock/pkg/ds4"

	"github.com/egoist/mygo/ui"
)

func connectionName(connection ds4.Connection) string {
	if connection == ds4.Bluetooth {
		return "蓝牙"
	}
	return "USB 有线"
}

func deviceName(info ds4.DeviceInfo) string {
	id := info.Serial
	if len(id) >= 6 {
		id = id[len(id)-6:]
	} else {
		hash := sha256.Sum256([]byte(info.ID))
		id = fmt.Sprintf("%x", hash[:3])
	}
	return fmt.Sprintf("%s · %s", info.Name, id)
}

func (a *App) header(c *ui.Context) {
	state := a.state
	t := c.Theme()
	ui.Column(c).
		WidthPercent(100).
		Shrink(0).
		Background(t.Surface).
		Padding(t.Space(4)).
		Radius(t.Radius * 2).
		Gap(t.Space(2)).
		Children(func() {
			ui.Row(c).WidthPercent(100).Gap(t.Space(3)).Justify(ui.SpaceBetween).Children(func() {
				a.devices(c)
				ui.Column(c).Gap(t.Space(2)).AlignItems(ui.End).Children(func() {
					a.battery(c)
					ui.Row(c).Gap(t.Space(2)).Children(func() {
						a.xboxSwitch(c)
						ui.Button(c, "呼叫").FontSize(t.Rem(0.85)).Height(t.Space(6.5)).Width(t.Space(20.5)).
							Disabled(!a.ready()).OnClick(a.call)
						a.disconnectButton(c)
					})
				})
			})
			a.xboxStatus(c)
			if state.Error != "" {
				ui.Text(c, state.Error).WidthPercent(100).MaxLines(1).FontSize(t.Rem(0.85)).TextColor(t.Danger)
			}
			if a.settingsError != "" {
				ui.Text(c, a.settingsError).WidthPercent(100).FontSize(t.Rem(0.85)).TextColor(t.Danger)
			}
		})
}

func (a *App) disconnectButton(c *ui.Context) {
	t := c.Theme()
	split := ui.SplitButton(c, "断开")
	split.Group.Height(t.Space(6.5)).Width(t.Space(20.5))
	split.Button.FontSize(t.Rem(0.85)).Width(t.Space(13)).
		Disabled(!a.canDisconnect()).Tooltip("断开蓝牙连接").OnClick(a.disconnect)
	split.Arrow.Label("自动断开时间").PopoverMenuButton(func(menu *ui.Menu) {
		for _, minutes := range idleDisconnectOptions {
			label := fmt.Sprintf("%d 分钟", minutes)
			if menu.Item(label).Checked(minutes == a.settings.AutoDisconnectMinutes).Chosen() {
				a.setIdleDisconnectMinutes(minutes)
			}
		}
	})
}

func (a *App) devices(c *ui.Context) {
	t := c.Theme()
	state := a.state
	selected := state.Selected
	selectBox := ui.SelectBase(c, &selected)
	selectBox.Trigger.
		Label("选择设备").
		Justify(ui.SpaceBetween).
		AlignItems(ui.Center).
		Width(t.Space(48)).
		Padding(t.Space(1.5), t.Space(2.5)).
		Radius(t.Radius).
		Disabled(len(state.Devices) == 0).
		Children(func() {
			name := "选择设备"
			if len(state.Devices) == 0 {
				name = "无可用设备"
			} else if info := a.selectedDevice(); info.ID != "" {
				name = deviceName(info)
			}
			status := "未连接"
			if info := a.selectedDevice(); info.ID != "" {
				status = connectionName(info.Connection) + " · 正在连接…"
				if state.Connected {
					status = connectionName(info.Connection) + " · 已连接"
				}
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1.5)).Children(func() {
				ui.Text(c, name).FontSize(t.Rem(1.15)).SingleLine()
				ui.Text(c, status).FontSize(t.Rem(0.85)).TextColor(t.TextMuted)
			})
			ui.Box(c).Size(t.Space(4), t.Space(4)).Draw(
				func(p *ui.Painter, r ui.Rect) {
					x := r.X + r.W/2
					y := r.Y + r.H/2
					color := t.Text
					unit := t.Space(0.25)

					p.StrokePolyline([][2]float32{
						{x - 3.5*unit, y - 2*unit},
						{x, y - 5.5*unit},
						{x + 3.5*unit, y - 2*unit},
					}, t.Space(0.375), color)

					p.StrokePolyline([][2]float32{
						{x - 3.5*unit, y + 2*unit},
						{x, y + 5.5*unit},
						{x + 3.5*unit, y + 2*unit},
					}, t.Space(0.375), color)
				},
			)
		})
	if selectBox.Trigger.Hovered() {
		selectBox.Trigger.Background(t.SurfaceHover)
	}
	selectBox.Popup(func(panel ui.Element) {
		panel.Margin(t.Space(1), 0, 0, 0).Padding(t.Space(1)).Radius(t.Radius).Background(t.Background).Border(t.Space(0.25), t.Border).Shadow(0, t.Space(1.5), t.Space(5), 0, t.Text.Alpha(0.12))
		for _, info := range state.Devices {
			item := selectBox.Item(info.ID).Padding(t.Space(1.5), t.Space(2.5)).Radius(t.Radius)
			if item.Highlighted() {
				item.Background(t.Accent).TextColor(t.AccentText)
			}
			item.Children(func() {
				ui.Text(c, deviceName(info)+" · "+connectionName(info.Connection)).FontSize(t.Rem(0.95))
			})
		}
	})
	if selectBox.Trigger.Changed() {
		a.selectDevice(selected)
	}
}

func batterySegments(connected bool, input ds4.InputState) (steady int, charging bool) {
	if !connected || !input.BatteryKnown {
		return 0, false
	}
	if input.Full {
		return 3, false
	}

	percent := min(max(input.BatteryPercent, 0), 100)
	segments := (percent*3 + 99) / 100
	if input.Charging {
		return max(segments-1, 0), true
	}
	return segments, false
}

func (a *App) battery(c *ui.Context) {
	t := c.Theme()
	state := a.state.Input
	steady, charging := batterySegments(a.state.Connected, state)
	ui.Box(c).Size(t.Space(7.5), t.Space(4)).Label("手柄电量").Draw(func(p *ui.Painter, r ui.Rect) {
		color := t.Success
		if state.BatteryPercent <= 20 {
			color = t.Danger
		}
		pixelScale := p.Scale()
		snap := func(value float32) float32 {
			return float32(math.Round(float64(value*pixelScale))) / pixelScale
		}
		border := max(1/pixelScale, snap(t.Space(0.25)))
		gap := snap(t.Space(0.5))
		width, height := snap(t.Space(6.5)), snap(t.Space(3.5))
		x, y := snap(r.X), snap(r.Y+(r.H-height)/2)
		radius := snap(t.Space(0.5))
		outline := t.Text

		p.Fill(ui.Rect{X: x, Y: y, W: width, H: height}, outline, radius)
		p.Fill(ui.Rect{X: x + border, Y: y + border, W: width - 2*border, H: height - 2*border}, t.Surface, max(radius-border, 0))
		tipWidth, tipHeight := snap(t.Space(0.5)), snap(t.Space(1.5))
		p.Fill(ui.Rect{X: x + width + border, Y: snap(y + (height-tipHeight)/2), W: tipWidth, H: tipHeight}, outline, 0)

		lit := steady
		if charging {
			const halfPeriod = 500 * time.Millisecond
			phase := time.Duration(p.Now().UnixNano())
			if phase/halfPeriod%2 == 0 {
				lit++
			}
			p.After(halfPeriod - phase%halfPeriod)
		}

		inset := border + gap
		barWidth := (width - 2*inset - 2*gap) / 3
		for i := range lit {
			start := x + inset + float32(i)*(barWidth+gap)
			left, right := snap(start), snap(start+barWidth)
			p.Fill(ui.Rect{X: left, Y: y + inset, W: right - left, H: height - 2*inset}, color, 0)
		}
	})
}
