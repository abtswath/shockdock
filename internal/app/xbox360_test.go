package app

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"shockdock/pkg/ds4"
	"shockdock/pkg/vigembus"

	"github.com/egoist/mygo/ui"
)

func TestXbox360Report(t *testing.T) {
	input := ds4.InputState{
		Buttons:      ds4.Cross | ds4.Square | ds4.Up | ds4.Right | ds4.PS | ds4.Touchpad | ds4.L2,
		LeftStick:    ds4.Stick{X: -1, Y: -1},
		RightStick:   ds4.Stick{X: 1, Y: 1},
		LeftTrigger:  0.5,
		RightTrigger: 1,
	}
	want := vigembus.Report{
		Buttons:     vigembus.A | vigembus.X | vigembus.DPadUp | vigembus.DPadRight | vigembus.Guide,
		LeftTrigger: 128, RightTrigger: 255,
		LeftX: -32768, LeftY: 32767, RightX: 32767, RightY: -32768,
	}
	if got := xbox360Report(input); got != want {
		t.Fatalf("report = %+v, want %+v", got, want)
	}
}

func TestXboxSwitchFollowsControllerResult(t *testing.T) {
	a, _ := testApp()
	a.settingsPath = filepath.Join(t.TempDir(), "config.json")
	a.xboxStage = xboxChecking
	a.xboxRevision = 2
	a.applyXboxStatus(controllerStatus{XboxRevision: 1, XboxEnabled: true})
	if a.xboxOn {
		t.Fatal("old enable result turned the switch on")
	}
	a.applyXboxStatus(controllerStatus{XboxRevision: 2, XboxEnabled: true})
	if saved, err := loadSettings(a.settingsPath); !a.xboxOn || err != nil || !saved.EmulateXbox360 {
		t.Fatalf("enable result was not persisted: %+v, %v", saved, err)
	}
	a.applyXboxStatus(controllerStatus{XboxRevision: 2, XboxError: "通信失败"})
	if saved, err := loadSettings(a.settingsPath); a.xboxOn || err != nil || saved.EmulateXbox360 || a.xboxError != "通信失败" {
		t.Fatalf("failed controller remained active: %+v, %v", saved, err)
	}
}

func TestXboxSwitchRequiresConnectedController(t *testing.T) {
	a, _ := testApp()
	connected := a.state
	connectedStatus := a.status
	a.applySnapshot(ControllerSnapshot{})
	a.applyStatus(controllerStatus{})
	view := ui.NewTester(a.view, 800, 600)
	const label = "模拟 Xbox 360 手柄"
	if control, ok := view.AccessByRole(ui.RoleSwitch, label); !ok || !control.Disabled || control.Checked {
		t.Fatalf("disconnected switch = %+v", control)
	}
	a.setXbox360(true)
	if a.xboxRevision != 0 || a.xboxStage != xboxIdle {
		t.Fatal("disconnected controller started emulation")
	}
	a.settings.EmulateXbox360 = true
	a.applyStatus(controllerStatus{})
	if a.xboxRevision != 0 || a.xboxStage != xboxIdle {
		t.Fatal("restored emulation before a controller was connected")
	}

	a.xboxRevision = 1
	a.xboxOn = true
	view.Frame()
	if control, ok := view.AccessByRole(ui.RoleSwitch, label); !ok || !control.Disabled || !control.Checked {
		t.Fatalf("disconnected switch while emulating = %+v", control)
	}
	a.setXbox360(false)
	if !a.settings.EmulateXbox360 || a.xboxStage != xboxIdle || len(a.pendingErrors) != 0 {
		t.Fatal("disconnected controller attempted to disable emulation")
	}

	a.applySnapshot(connected)
	a.applyStatus(connectedStatus)
	view.Frame()
	if control, ok := view.AccessByRole(ui.RoleSwitch, label); !ok || control.Disabled || !control.Checked {
		t.Fatalf("reconnected switch = %+v", control)
	}
}

func TestXboxInstallPromptDecline(t *testing.T) {
	a, _ := testApp()
	a.xboxStage = xboxConfirm
	view := ui.NewTester(a.view, 800, 600)
	if err := view.Click("否"); err != nil {
		t.Fatal(err)
	}
	if a.xboxStage != xboxIdle || a.xboxOn {
		t.Fatal("declining installation did not leave the switch off")
	}
}

func TestXboxProgressDialogAndErrorToast(t *testing.T) {
	a, controller := testApp()
	a.xboxStage = xboxChecking
	view := ui.NewTester(a.view, 800, 600)
	if view.HasText("正在连接 ViGEmBus…") {
		t.Fatal("connection status has a visible row")
	}
	a.xboxStage = xboxDownloading
	a.xboxProgress = vigembus.DownloadProgress{Received: 25, Total: 100}
	view.Frame()
	if !view.HasText("正在下载 ViGEmBus… 25%") {
		t.Fatal("download progress is missing")
	}
	_ = view.Click("呼叫")
	if len(controller.called) != 0 {
		t.Fatal("download dialog did not block the dashboard")
	}
	a.xboxProgress = vigembus.DownloadProgress{Received: 100, Total: 100}
	view.Frame()
	if !view.HasText("正在安装 ViGEmBus…") {
		t.Fatal("installation progress is missing")
	}
	a.failXboxAttempt(errors.New("安装失败"))
	view.Frame()
	if view.HasText("正在安装 ViGEmBus…") || !view.HasText("安装失败") {
		t.Fatal("failure did not replace the dialog with a toast")
	}
	view.Advance(5 * time.Second)
	if view.HasText("安装失败") {
		t.Fatal("error toast did not expire")
	}
	a.xboxStage = xboxClosing
	view.Frame()
	if view.HasText("正在关闭 Xbox 360 模拟…") {
		t.Fatal("closing status has a visible row")
	}
}

func TestGameRumbleResumesAfterLocalTest(t *testing.T) {
	s, _, device := idleSession(t)
	s.vibrating = true
	rumble := vigembus.Rumble{Large: 120, Small: 30}
	s.receiveXboxFeedback(xbox360Feedback{rumble: rumble})
	select {
	case report := <-device.output:
		t.Fatalf("game output interrupted the local test: %+v", report)
	default:
	}
	s.vibrating = false
	s.applyGameRumble()
	if got := waitFor(t, device.output); !slices.Equal(got, ds4.RumbleReport(ds4.Bluetooth, 120, 30)) {
		t.Fatalf("game vibration = %v", got)
	}
	s.receiveXboxFeedback(xbox360Feedback{rumble: vigembus.Rumble{}})
	if got := waitFor(t, device.output); !slices.Equal(got, ds4.RumbleReport(ds4.Bluetooth, 0, 0)) {
		t.Fatalf("game zero did not stop vibration: %v", got)
	}
	s.receiveXboxFeedback(xbox360Feedback{err: errors.New("driver stopped")})
	if s.status.XboxError == "" || s.status.XboxEnabled {
		t.Fatal("driver error did not clear emulation")
	}
}
