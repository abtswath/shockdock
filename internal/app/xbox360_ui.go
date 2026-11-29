package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"shockdock/pkg/vigembus"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type xbox360Stage uint8

const (
	xboxIdle xbox360Stage = iota
	xboxChecking
	xboxConfirm
	xboxDownloading
	xboxInstalling
	xboxClosing
)

func (a *App) canToggleXbox360() bool {
	return a.ready() && a.xboxStage == xboxIdle
}

func (a *App) xboxSwitch(c *ui.Context) {
	const label = "模拟 Xbox 360 手柄"
	t := c.Theme()
	on := a.xboxOn
	ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Shrink(0).Children(func() {
		ui.Switch(c, &on).Label(label).Disabled(!a.canToggleXbox360()).OnChange(func() {
			if on {
				a.startXbox360(false)
			} else {
				a.stopXbox360()
			}
		})
		ui.Text(c, label).FontSize(t.Rem(0.85)).SingleLine()
	})
}

func (a *App) xboxStatus(c *ui.Context) {
	t := c.Theme()
	switch a.xboxStage {
	case xboxChecking:
		ui.Text(c, "正在连接 ViGEmBus…").FontSize(t.Rem(0.85))
	case xboxDownloading:
		value := -1.0
		label := "正在下载 ViGEmBus…"
		if a.xboxProgress.Total > 0 {
			value = float64(a.xboxProgress.Received) / float64(a.xboxProgress.Total)
			label = fmt.Sprintf("正在下载 ViGEmBus… %.0f%%", value*100)
		}
		ui.Text(c, label).FontSize(t.Rem(0.85))
		ui.Progress(c, value).Label("ViGEmBus 下载进度").WidthPercent(100)
	case xboxInstalling:
		ui.Text(c, "ViGEmBus 下载完成，正在安装…").FontSize(t.Rem(0.85))
	case xboxClosing:
		ui.Text(c, "正在关闭 Xbox 360 模拟…").FontSize(t.Rem(0.85))
	}
	if a.xboxError != "" {
		ui.Text(c, a.xboxError).WidthPercent(100).FontSize(t.Rem(0.85)).TextColor(t.Danger)
	}
}

func (a *App) xboxInstallPrompt(c *ui.Context) {
	if a.xboxStage != xboxConfirm {
		return
	}
	t := c.Theme()
	open := true
	ui.Modal(c, &open, func() {
		ui.Text(c, "该功能需要安装 ViGEmBus 驱动，是否继续？")
		ui.Row(c).Justify(ui.End).Gap(t.Space(2)).Children(func() {
			ui.Button(c, "否").OnClick(a.declineXboxInstall)
			ui.PrimaryButton(c, "是").Disabled(!a.ready()).OnClick(a.installXbox360Driver)
		})
	})
	if !open {
		a.declineXboxInstall()
	}
}

func (a *App) declineXboxInstall() {
	if a.xboxStage == xboxConfirm {
		a.xboxStage = xboxIdle
		a.invalidate()
	}
}

func (a *App) startXbox360(restore bool) {
	if !a.canToggleXbox360() {
		return
	}
	a.xboxRevision++
	revision := a.xboxRevision
	a.xboxStage = xboxChecking
	a.xboxError = ""
	a.invalidate()
	a.runXboxOperation(func() {
		err := a.connectXbox360(revision)
		if err == nil || a.Context.Err() != nil {
			return
		}
		mygo.RunOnMain(func() {
			if a.Context.Err() != nil || revision != a.xboxRevision {
				return
			}
			if !restore && errors.Is(err, vigembus.ErrDriverMissing) {
				a.xboxStage = xboxIdle
				if a.ready() {
					a.xboxStage = xboxConfirm
				}
				a.invalidate()
				return
			}
			a.failXboxAttempt(err)
		})
	})
}

func (a *App) connectXbox360(revision uint64) error {
	ctx, cancel := context.WithTimeout(a.Context, 8*time.Second)
	defer cancel()
	device, err := vigembus.OpenXbox360(ctx)
	if err != nil {
		return err
	}
	if err := a.controller.SetXbox360(revision, device); err != nil {
		return errors.Join(err, device.Close())
	}
	return nil
}

func (a *App) installXbox360Driver() {
	if a.xboxStage != xboxConfirm || !a.ready() {
		return
	}
	revision := a.xboxRevision
	var owner uintptr
	if a.window != nil {
		owner = a.window.NativeHandle()
	}
	a.xboxStage = xboxDownloading
	a.xboxProgress = vigembus.DownloadProgress{}
	a.invalidate()
	a.runXboxOperation(func() {
		err := vigembus.InstallLatest(a.Context, owner, func(progress vigembus.DownloadProgress) {
			mygo.RunOnMain(func() {
				if a.Context.Err() != nil || revision != a.xboxRevision || a.xboxStage != xboxDownloading {
					return
				}
				a.xboxProgress = progress
				if progress.Received == progress.Total {
					a.xboxStage = xboxInstalling
				}
				a.invalidate()
			})
		})
		if err == nil {
			err = a.connectXbox360(revision)
		}
		if err != nil && a.Context.Err() == nil {
			mygo.RunOnMain(func() {
				if a.Context.Err() == nil && revision == a.xboxRevision {
					a.failXboxAttempt(err)
				}
			})
		}
	})
}

func (a *App) runXboxOperation(operation func()) {
	a.xboxWork.Add(1)
	go func() {
		defer a.xboxWork.Done()
		operation()
	}()
}

func (a *App) stopXbox360() {
	if !a.canToggleXbox360() {
		return
	}
	next := a.settings
	next.EmulateXbox360 = false
	if a.updateSettings(next) {
		a.xboxError = ""
		a.requestXboxClose()
	}
}

func (a *App) requestXboxClose() {
	a.xboxStage = xboxClosing
	revision := a.xboxRevision
	a.runXboxOperation(func() {
		if err := a.controller.SetXbox360(revision, nil); err != nil && a.Context.Err() == nil {
			mygo.RunOnMain(func() {
				if a.Context.Err() == nil && revision == a.xboxRevision {
					a.failXboxAttempt(err)
				}
			})
		}
	})
	a.invalidate()
}

func (a *App) failXboxAttempt(err error) {
	a.xboxError = err.Error()
	a.xboxStage = xboxIdle
	a.xboxOn = false
	if a.settings.EmulateXbox360 {
		next := a.settings
		next.EmulateXbox360 = false
		a.updateSettings(next)
	}
	a.invalidate()
}

func (a *App) applyXboxSnapshot(snapshot ControllerSnapshot) {
	if a.xboxRevision == 0 || snapshot.XboxRevision != a.xboxRevision {
		return
	}
	if snapshot.XboxError != "" {
		if snapshot.XboxError != a.xboxError || a.xboxStage != xboxIdle || a.xboxOn {
			a.failXboxAttempt(errors.New(snapshot.XboxError))
		}
		return
	}
	if a.xboxStage == xboxClosing && !snapshot.XboxEnabled {
		a.xboxStage = xboxIdle
		a.xboxOn = false
		a.invalidate()
		return
	}
	if snapshot.XboxEnabled && (a.xboxStage == xboxChecking || a.xboxStage == xboxDownloading || a.xboxStage == xboxInstalling) {
		next := a.settings
		next.EmulateXbox360 = true
		if !a.settings.EmulateXbox360 && !a.updateSettings(next) {
			a.requestXboxClose()
			return
		}
		a.xboxOn = true
		a.xboxStage = xboxIdle
		a.invalidate()
	}
}
