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

func (a *App) xboxInstallDialog(c *ui.Context) {
	if a.xboxStage != xboxConfirm && a.xboxStage != xboxDownloading {
		return
	}
	t := c.Theme()
	open := true
	ui.Modal(c, &open, func() {
		switch a.xboxStage {
		case xboxConfirm:
			ui.Text(c, "该功能需要安装 ViGEmBus 驱动，是否继续？")
			ui.Row(c).Justify(ui.End).Gap(t.Space(2)).Children(func() {
				ui.Button(c, "否").OnClick(a.declineXboxInstall)
				ui.PrimaryButton(c, "是").Disabled(!a.ready()).OnClick(a.installXbox360Driver)
			})
		case xboxDownloading:
			a.xboxProgressMu.Lock()
			progress := a.xboxProgress
			a.xboxProgressMu.Unlock()
			if progress.Total > 0 && progress.Received == progress.Total {
				ui.Text(c, "正在安装 ViGEmBus…")
				ui.Progress(c, -1).Label("ViGEmBus 安装进度").WidthPercent(100)
				return
			}
			c.After(time.Second / 30)
			value := -1.0
			label := "正在下载 ViGEmBus…"
			if progress.Total > 0 {
				value = float64(progress.Received) / float64(progress.Total)
				label = fmt.Sprintf("正在下载 ViGEmBus… %.0f%%", value*100)
			}
			ui.Text(c, label)
			ui.Progress(c, value).Label("ViGEmBus 下载进度").WidthPercent(100)
		}
	}).Width(t.Space(88)).Label("ViGEmBus 驱动")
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
	if a.xboxStage != xboxIdle || (restore && !a.status.Connected) || (!restore && !a.ready()) {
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
	a.xboxStage = xboxDownloading
	a.xboxProgressMu.Lock()
	a.xboxProgress = vigembus.DownloadProgress{}
	a.xboxProgressMu.Unlock()
	a.invalidate()
	a.runXboxOperation(func() {
		err := vigembus.InstallLatest(a.Context, 0, func(progress vigembus.DownloadProgress) {
			a.xboxProgressMu.Lock()
			a.xboxProgress = progress
			a.xboxProgressMu.Unlock()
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
	a.showError(a.xboxError)
}

func (a *App) applyXboxStatus(status controllerStatus) {
	if a.xboxRevision == 0 || status.XboxRevision != a.xboxRevision {
		return
	}
	if status.XboxError != "" {
		if status.XboxError != a.xboxError || a.xboxStage != xboxIdle || a.xboxOn {
			a.failXboxAttempt(errors.New(status.XboxError))
		}
		return
	}
	if a.xboxStage == xboxClosing && !status.XboxEnabled {
		a.xboxStage = xboxIdle
		a.xboxOn = false
		a.invalidate()
		return
	}
	if status.XboxEnabled && (a.xboxStage == xboxChecking || a.xboxStage == xboxDownloading) {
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
