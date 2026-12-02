package app

import (
	"fmt"
	"log"

	"shockdock/resources"

	"github.com/egoist/mygo"
)

func (a *App) createTray() error {
	a.batteryItem = &mygo.MenuItem{Label: a.batteryStatus(), Disabled: true}
	a.xboxItem = &mygo.MenuItem{
		Label:    xbox360Label,
		Type:     mygo.MenuItemCheckbox,
		Disabled: !a.canToggleXbox360(),
		Checked:  a.xboxOn,
		Click: func(item *mygo.MenuItem, _ *mygo.Window) {
			a.setXbox360(item.IsChecked())
			a.updateTrayXboxSwitch()
		},
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		a.batteryItem,
		mygo.Separator(),
		a.xboxItem,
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
	if !a.status.Connected {
		return "手柄未连接"
	}
	if !a.status.BatteryKnown {
		return "电量未知"
	}
	status := fmt.Sprintf("电量：%d%%", a.status.Battery)
	if a.status.Full {
		return status + " · 已充满"
	}
	if a.status.Charging {
		return status + " · 充电中"
	}
	return status
}

func (a *App) updateTray() {
	if a.tray == nil {
		return
	}
	a.updateTrayXboxSwitch()
	status := a.batteryStatus()
	if a.batteryItem.Label != status {
		a.batteryItem.SetLabel(status)
		a.tray.SetToolTip("ShockDock · " + status)
	}
	if a.shouldWarnLowBattery() {
		notification := mygo.NewNotification(mygo.NotificationOptions{
			ID:   "shockdock-low-battery-" + a.status.Selected,
			Body: "手柄电量低",
		})
		notification.OnClick(a.createMainWindow)
		if err := notification.Show(); err != nil {
			log.Printf("发送低电量通知失败：%v", err)
		}
	}
}

func (a *App) updateTrayXboxSwitch() {
	if a.xboxItem == nil {
		return
	}
	if a.xboxItem.IsChecked() != a.xboxOn {
		a.xboxItem.SetChecked(a.xboxOn)
	}
	if enabled := a.canToggleXbox360(); a.xboxItem.IsEnabled() != enabled {
		a.xboxItem.SetEnabled(enabled)
	}
}

func (a *App) shouldWarnLowBattery() bool {
	id := a.status.Selected
	if !a.status.Connected || id == "" || !a.status.BatteryKnown {
		return false
	}
	if a.status.Battery > 20 {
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
