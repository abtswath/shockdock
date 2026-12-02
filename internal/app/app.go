package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"shockdock/pkg/ds4"
	"shockdock/pkg/vigembus"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type App struct {
	App         *mygo.Application
	window      *mygo.Window
	tray        *mygo.Tray
	batteryItem *mygo.MenuItem
	quitting    bool
	drawing     controllerDrawing

	controller   DeviceController
	settings     settings
	settingsPath string
	xboxStage    xbox360Stage
	xboxRevision uint64
	xboxOn       bool
	xboxError    string
	xboxProgress vigembus.DownloadProgress
	xboxWork     sync.WaitGroup

	state              ControllerSnapshot
	strength           float64
	selecting          string
	pendingErrors      []string
	touchTrails        [2][]touchSample
	lowBatteryNotified map[string]bool

	Context context.Context
	cancel  context.CancelFunc
}

func New() *App {
	ctx, cancel := context.WithCancel(context.Background())
	controller := NewController(ctx)

	a := &App{
		App:        mygo.App,
		Context:    ctx,
		cancel:     cancel,
		controller: controller,
		strength:   50,
		settings:   settings{AutoDisconnectMinutes: defaultIdleDisconnectMinutes},
	}
	home, err := os.UserHomeDir()
	if err == nil {
		a.settingsPath = filepath.Join(home, ".shockdock", "config.json")
		a.settings, err = loadSettings(a.settingsPath)
	}
	if err != nil {
		a.showError(fmt.Sprintf("读取配置失败：%v", err))
	}
	controller.SetIdleDisconnectMinutes(a.settings.AutoDisconnectMinutes)
	return a
}

func (a *App) createMainWindow() {
	if a.window != nil {
		a.window.Show()
		a.window.Focus()
		return
	}
	a.window = mygo.NewWindow(mygo.WindowOptions{
		Title:          "ShockDock",
		Content:        ui.View(a.view),
		MinWidth:       800,
		MinHeight:      600,
		Width:          960,
		Height:         760,
		UseContentSize: true,
	})
	a.window.OnClose(a.closeWindow)
	a.window.OnClosed(func() {
		a.window = nil
	})
	a.window.Center()
	a.window.Focus()
}

func (a *App) Run() error {
	var startupErr error
	a.App.SetName("ShockDock")
	a.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		a.quitting = true
	})
	a.App.OnQuitCanceled(func() {
		a.quitting = false
	})
	a.App.OnWillQuit(func(e *mygo.QuitEvent) {
		if a.tray != nil {
			a.tray.Destroy()
		}
	})
	a.App.WhenReady(func() {
		if startupErr = a.createTray(); startupErr != nil {
			a.App.Quit()
			return
		}
		a.createMainWindow()
		go a.listen(a.Context, a.controller.Events(), mygo.RunOnMain)
	})
	err := a.App.Run()
	a.cancel()
	a.xboxWork.Wait()
	return errors.Join(startupErr, err, a.controller.Close())
}

func (a *App) closeWindow(e *mygo.CloseEvent) {
	if !a.quitting && a.tray != nil {
		e.PreventDefault()
		e.Window.Hide()
	}
}

func (a *App) view(c *ui.Context) {
	a.initTheme(c)
	t := c.Theme()
	ui.Column(c).Padding(t.Space(4)).Gap(t.Space(4)).Fill().Children(func() {
		a.header(c)
		a.gamepad(c)
		a.footer(c)
	})
	a.xboxInstallDialog(c)
	for _, message := range a.pendingErrors {
		c.AddToast(ui.Toast{ID: message, Title: message, Type: "error"})
	}
	a.pendingErrors = nil
}

func (a *App) initTheme(c *ui.Context) {
	t := c.Theme()
	t.WithPreferences(c.Preferences())
	if !t.Dark {
		t.Background = ui.Hex("#F7F8FA")
		t.Surface = ui.Hex("#FFFFFF")
	}
	c.SetTheme(t)
}

func (a *App) selectedDevice() ds4.DeviceInfo {
	for _, info := range a.state.Devices {
		if info.ID == a.state.Selected {
			return info
		}
	}
	return ds4.DeviceInfo{}
}

func (a *App) invalidate() {
	if a.window != nil {
		a.window.Invalidate()
	}
}

func (a *App) ready() bool {
	return a.controller != nil && a.state.Connected && a.state.Selected != ""
}

func (a *App) setStrength(value float64) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	a.strength = min(max(value, 0), 100)
	a.invalidate()
}

func (a *App) request(err error) {
	if err != nil {
		a.showError(err.Error())
	}
}

func (a *App) showError(message string) {
	if len(a.pendingErrors) == 3 {
		a.pendingErrors = a.pendingErrors[1:]
	}
	a.pendingErrors = append(a.pendingErrors, message)
	a.invalidate()
}

func (a *App) selectDevice(id string) {
	if a.controller == nil || id == a.state.Selected {
		return
	}
	err := a.controller.Select(id)
	a.request(err)
	if err != nil {
		return
	}
	a.selecting = id
	a.state.Selected = id
	a.state.Connected = false
	a.state.Input = ds4.InputState{}
	a.touchTrails = [2][]touchSample{}
	a.updateTray()
	a.invalidate()
}

func (a *App) call() {
	if a.ready() {
		a.request(a.controller.Call(a.state.Selected))
	}
}

func (a *App) canDisconnect() bool {
	return a.ready() && a.selectedDevice().Connection == ds4.Bluetooth
}

func (a *App) disconnect() {
	if a.canDisconnect() {
		a.request(a.controller.Disconnect(a.state.Selected))
	}
}

func (a *App) vibrate(left, right bool) {
	if !a.ready() {
		return
	}
	strength := byte(a.strength*255/100 + 0.5)
	var leftStrength, rightStrength byte
	if left {
		leftStrength = strength
	}
	if right {
		rightStrength = strength
	}
	a.request(a.controller.Vibrate(a.state.Selected, leftStrength, rightStrength, time.Second))
}

func (a *App) applySnapshot(snapshot ControllerSnapshot) {
	a.applyXboxSnapshot(snapshot)
	if a.selecting != "" && snapshot.Selected != a.selecting && snapshot.Error == "" {
		for _, info := range snapshot.Devices {
			if info.ID == a.selecting {
				return
			}
		}
	}
	if snapshot.Error != "" && (snapshot.Error != a.state.Error || snapshot.Selected != a.state.Selected) {
		a.showError(snapshot.Error)
	}
	a.updateTouchTrails(snapshot, time.Now())
	a.selecting = ""
	a.state = snapshot
	a.state.Devices = slices.Clone(snapshot.Devices)
	if !a.ready() {
		a.declineXboxInstall()
	} else if a.xboxRevision == 0 && a.settings.EmulateXbox360 {
		a.startXbox360(true)
	}
	a.updateTray()
	a.invalidate()
}

func (a *App) listen(ctx context.Context, events <-chan ControllerSnapshot, dispatch func(func())) {
	ticker := time.NewTicker(time.Second / 60)
	defer ticker.Stop()
	var latest atomic.Pointer[ControllerSnapshot]
	var scheduled atomic.Bool
	for {
		select {
		case <-ctx.Done():
			return
		case snapshot, ok := <-events:
			if !ok {
				return
			}
			latest.Store(&snapshot)
		case <-ticker.C:
			if latest.Load() != nil && scheduled.CompareAndSwap(false, true) {
				dispatch(func() {
					defer scheduled.Store(false)
					if snapshot := latest.Swap(nil); snapshot != nil && ctx.Err() == nil {
						a.applySnapshot(*snapshot)
					}
				})
			}
		}
	}
}
