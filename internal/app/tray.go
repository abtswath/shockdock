package app

import (
	"fmt"
	"log"

	"shockdock/resources"

	"github.com/egoist/mygo"
)

func (a *App) createTray() error {
	a.batteryItem = &mygo.MenuItem{Label: a.batteryStatus(), Disabled: true}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		a.batteryItem,
		mygo.Separator(),
		{Label: "退出", Role: mygo.RoleQuit},
	})
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "shockdock",
		Icon:    resources.Icon,
		ToolTip: "ShockDock · " + a.batteryStatus(),
		Menu:    menu,
	})
	if err != nil {
		return fmt.Errorf("创建系统托盘：%w", err)
	}
	a.tray = tray
	a.tray.OnClick(a.createMainWindow)
	return nil
}

func (a *App) batteryStatus() string {
	if !a.state.Connected {
		return "手柄未连接"
	}
	input := a.state.Input
	if !input.BatteryKnown {
		return "电量未知"
	}
	status := fmt.Sprintf("电量：%d%%", input.BatteryPercent)
	if input.Full {
		return status + " · 已充满"
	}
	if input.Charging {
		return status + " · 充电中"
	}
	return status
}

func (a *App) updateTray() {
	if a.tray == nil {
		return
	}
	status := a.batteryStatus()
	if a.batteryItem.Label != status {
		a.batteryItem.SetLabel(status)
		a.tray.SetToolTip("ShockDock · " + status)
	}
	if a.shouldWarnLowBattery() {
		notification := mygo.NewNotification(mygo.NotificationOptions{
			ID:   "shockdock-low-battery-" + a.state.Selected,
			Body: "手柄电量低",
		})
		notification.OnClick(a.createMainWindow)
		if err := notification.Show(); err != nil {
			log.Printf("发送低电量通知失败：%v", err)
		}
	}
}

func (a *App) shouldWarnLowBattery() bool {
	input := a.state.Input
	id := a.state.Selected
	if !a.state.Connected || id == "" || !input.BatteryKnown {
		return false
	}
	if input.BatteryPercent > 20 {
		delete(a.lowBatteryNotified, id)
		return false
	}
	if a.lowBatteryNotified[id] {
		return false
	}
	if a.lowBatteryNotified == nil {
		a.lowBatteryNotified = make(map[string]bool)
	}
	a.lowBatteryNotified[id] = true
	return true
}
