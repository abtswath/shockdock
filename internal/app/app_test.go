package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"shockdock/pkg/ds4"

	"github.com/egoist/mygo/ui"
)

type vibrationRequest struct {
	id       string
	left     byte
	right    byte
	duration time.Duration
}

type fakeController struct {
	selected     []string
	called       []string
	disconnected []string
	vibrations   []vibrationRequest
	idleMinutes  int
	err          error
}

func (f *fakeController) Select(id string) error {
	f.selected = append(f.selected, id)
	return f.err
}

func (f *fakeController) Call(id string) error {
	f.called = append(f.called, id)
	return f.err
}

func (f *fakeController) Disconnect(id string) error {
	f.disconnected = append(f.disconnected, id)
	return f.err
}

func (f *fakeController) SetIdleDisconnectMinutes(minutes int) {
	f.idleMinutes = minutes
}

func (f *fakeController) SetXbox360(uint64, xbox360Target) error {
	return nil
}

func (f *fakeController) Vibrate(id string, left, right byte, duration time.Duration) error {
	f.vibrations = append(f.vibrations, vibrationRequest{id, left, right, duration})
	return f.err
}

func (f *fakeController) Subscribe() (<-chan ControllerSnapshot, func()) {
	return nil, func() {}
}

func (f *fakeController) StatusEvents() <-chan controllerStatus {
	return nil
}

func (f *fakeController) Close() error {
	return nil
}

func testApp() (*App, *fakeController) {
	fake := &fakeController{}
	model := &App{controller: fake, strength: 50, settings: settings{AutoDisconnectMinutes: defaultIdleDisconnectMinutes}}
	model.applySnapshot(ControllerSnapshot{
		Devices: []ds4.DeviceInfo{
			{ID: "a", Name: "DualShock 4", Serial: "aabbcc112233", Connection: ds4.USB},
			{ID: "b", Name: "DualShock 4", Serial: "aabbcc445566", Connection: ds4.Bluetooth},
		},
		Selected:  "a",
		Connected: true,
		Input:     ds4.InputState{Valid: true, BatteryKnown: true, BatteryPercent: 65},
	})
	model.applyStatus(controllerStatus{Selected: "a", Connected: true, BatteryKnown: true, Battery: 65})
	return model, fake
}

func TestAutoDisconnectSetting(t *testing.T) {
	a, controller := testApp()
	a.settingsPath = filepath.Join(t.TempDir(), ".shockdock", "config.json")
	view := ui.NewTester(a.view, 800, 600)
	if err := view.Click("自动断开时间"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("5 分钟"); err != nil {
		t.Fatal(err)
	}
	if controller.idleMinutes != 5 || len(controller.disconnected) != 0 {
		t.Fatalf("changing the timer triggered the wrong action: %+v", controller)
	}
	if saved, err := loadSettings(a.settingsPath); err != nil || saved.AutoDisconnectMinutes != 5 {
		t.Fatalf("saved settings: %+v, %v", saved, err)
	}
	a.setIdleDisconnectMinutes(30)
	if saved, err := loadSettings(a.settingsPath); err != nil || saved.AutoDisconnectMinutes != 30 {
		t.Fatalf("updated settings: %+v, %v", saved, err)
	}
	a.settingsPath = ""
	a.setIdleDisconnectMinutes(10)
	if a.settings.AutoDisconnectMinutes != 30 || controller.idleMinutes != 30 {
		t.Fatal("failed save changed the active setting")
	}
	view.Frame()
	if !view.HasText("保存配置失败：无法找到用户目录") {
		t.Fatal("saving failure did not show a toast")
	}
}

func TestControlEvents(t *testing.T) {
	model, controller := testApp()
	view := ui.NewTester(model.view, 800, 600)
	if err := view.Click("呼叫"); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"全部", "左", "右"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if len(controller.called) != 1 || controller.called[0] != "a" {
		t.Fatalf("call did not target selected controller: %+v", controller.called)
	}
	want := []vibrationRequest{
		{"a", 128, 128, time.Second},
		{"a", 128, 0, time.Second},
		{"a", 0, 128, time.Second},
	}
	if len(controller.vibrations) != len(want) {
		t.Fatalf("vibration events: %+v", controller.vibrations)
	}
	for i, request := range want {
		if controller.vibrations[i] != request {
			t.Errorf("vibration %d: got %+v, want %+v", i, controller.vibrations[i], request)
		}
	}

	controller.err = errors.New("测试操作失败")
	if err := view.Click("呼叫"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("测试操作失败") {
		t.Fatal("action error was not displayed")
	}
}

func TestTitleDeviceSelection(t *testing.T) {
	model, controller := testApp()
	view := ui.NewTester(model.view, 800, 600)
	if err := view.Click("选择设备"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("DualShock 4 · 445566 · 蓝牙"); err != nil {
		t.Fatal(err)
	}
	if model.state.Selected != "b" || len(controller.selected) != 1 || controller.selected[0] != "b" {
		t.Fatalf("selection: %q, requests: %+v", model.state.Selected, controller.selected)
	}
	if model.state.Connected || model.state.Input.Valid {
		t.Fatal("selection retained previous input")
	}
	_ = view.Click("呼叫")
	if len(controller.called) != 0 {
		t.Fatal("controls stayed enabled during selection")
	}
}

func TestDisconnectedControlsAndState(t *testing.T) {
	model, controller := testApp()
	model.applySnapshot(ControllerSnapshot{})
	view := ui.NewTester(model.view, 800, 600)
	for _, label := range []string{"呼叫", "断开", "全部", "左", "右"} {
		_ = view.Click(label)
	}
	if len(controller.called) != 0 || len(controller.vibrations) != 0 || len(controller.disconnected) != 0 {
		t.Fatal("disconnected controls emitted device requests")
	}
	if !view.HasText("无可用设备") || !view.HasText("--, --") || view.HasText("65%") {
		t.Fatalf("disconnected display: %v", view.Texts())
	}
}

func TestDisconnectButton(t *testing.T) {
	model, controller := testApp()
	model.state.Devices[0].Connection = ds4.Bluetooth
	view := ui.NewTester(model.view, 800, 600)
	if err := view.Click("断开"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(controller.disconnected, []string{"a"}) {
		t.Fatalf("disconnect targets: %v", controller.disconnected)
	}
	controller.err = errors.New("蓝牙断开失败")
	if err := view.Click("断开"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("蓝牙断开失败") {
		t.Fatal("disconnect error was not shown")
	}
	model.state.Devices[0].Connection = ds4.USB
	view.Frame()
	_ = view.Click("断开")
	if len(controller.disconnected) != 2 {
		t.Fatal("USB disconnect control was enabled")
	}
}

func TestSelectionIgnoresQueuedOldSnapshot(t *testing.T) {
	model, _ := testApp()
	state := model.state
	old := ControllerSnapshot{Devices: state.Devices, Selected: state.Selected, Connected: state.Connected, Input: state.Input}
	model.selectDevice("b")
	model.applySnapshot(old)
	if model.state.Selected != "b" || model.state.Connected || model.state.Input.Valid {
		t.Fatal("queued old snapshot reverted a pending selection")
	}
	current := old
	current.Selected = "b"
	current.Input.LeftStick.X = 0.5
	model.applySnapshot(current)
	if !model.ready() || model.state.Input.LeftStick.X != 0.5 {
		t.Fatal("new device snapshot was not applied")
	}
}

func TestRejectedSelectionPreservesCurrentDevice(t *testing.T) {
	model, controller := testApp()
	controller.err = errControllerBusy
	model.selectDevice("b")
	if model.state.Selected != "a" || !model.ready() {
		t.Fatal("rejected selection cleared the current device")
	}
	model.applySnapshot(ControllerSnapshot{Selected: "a", Connected: true})
	view := ui.NewTester(model.view, 800, 600)
	if !view.HasText(errControllerBusy.Error()) {
		t.Fatal("input refresh immediately erased an action error")
	}
}

func TestLayoutAndLiveCoordinates(t *testing.T) {
	for _, size := range [][2]int{{800, 600}, {960, 760}} {
		model, _ := testApp()
		model.state.Input.LeftStick = ds4.Stick{X: 1, Y: -0.5}
		model.state.Input.RightStick = ds4.Stick{X: -0.25, Y: 0}
		view := ui.NewTester(model.view, size[0], size[1])
		for _, text := range []string{"摇杆状态", "左摇杆", "右摇杆", "1.00, -0.50", "-0.25, 0.00", "振动测试", "全部"} {
			rect, ok := view.Find(text)
			if !ok || rect.X < 0 || rect.Y < 0 || rect.X+rect.W > float32(size[0]) || rect.Y+rect.H > float32(size[1]) {
				t.Errorf("%dx%d: %q out of bounds or absent: %+v", size[0], size[1], text, rect)
			}
		}
		if strings.Contains(strings.Join(view.Texts(), " "), "这里是手柄") {
			t.Fatal("placeholder still present")
		}
	}
}

func TestSliderPersistsAcrossInputUpdates(t *testing.T) {
	model, controller := testApp()
	view := ui.NewTester(model.view, 800, 600)
	rect, ok := view.Find("振动强度")
	if !ok {
		t.Fatal("strength slider is missing")
	}
	view.ClickAt(rect.X+rect.W*0.8, rect.Y+rect.H/2)
	strength := model.strength
	if strength <= 50 {
		t.Fatalf("slider did not update the app: %v", strength)
	}
	state := model.state
	model.applySnapshot(ControllerSnapshot{Devices: state.Devices, Selected: state.Selected, Connected: true, Input: state.Input})
	view.Frame()
	if model.strength != strength {
		t.Fatal("input refresh reset the slider")
	}
	if err := view.Click("全部"); err != nil {
		t.Fatal(err)
	}
	want := byte(strength*255/100 + 0.5)
	if len(controller.vibrations) != 1 || controller.vibrations[0].left != want || controller.vibrations[0].right != want {
		t.Fatalf("vibration did not use persisted strength: %+v", controller.vibrations)
	}
}

func TestAppPersistsStrengthAndCopiesSnapshot(t *testing.T) {
	a, _ := testApp()
	a.setStrength(75)
	snapshot := a.state
	snapshot.Devices = slices.Clone(snapshot.Devices)
	snapshot.Devices[0].Name = "new controller name"
	a.applySnapshot(snapshot)
	if a.strength != 75 {
		t.Fatalf("input refresh reset strength: %v", a.strength)
	}
	snapshot.Devices[0].Name = "changed outside the app"
	if a.state.Devices[0].Name == snapshot.Devices[0].Name {
		t.Fatal("app retained mutable snapshot data")
	}
	a.setStrength(200)
	if a.strength != 100 {
		t.Fatal("strength was not bounded to the slider range")
	}
}

func TestAppCoalescesPendingUIUpdates(t *testing.T) {
	a := &App{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan ControllerSnapshot, 1)
	callbacks := make(chan func(), 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		listenSnapshots(ctx, events, func(fn func()) {
			finished := make(chan struct{})
			callbacks <- func() {
				fn()
				close(finished)
			}
			<-finished
		}, a.applySnapshot)
	}()
	events <- ControllerSnapshot{Selected: "first"}
	apply := waitFor(t, callbacks)
	sendLatest(events, ControllerSnapshot{Selected: "second"})
	sendLatest(events, ControllerSnapshot{Selected: "third"})
	select {
	case <-callbacks:
		t.Fatal("queued multiple UI callbacks")
	case <-time.After(40 * time.Millisecond):
	}
	apply()
	if a.state.Selected != "third" {
		t.Fatalf("applied an obsolete snapshot: %+v", a.state)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("app listener did not stop")
	}
}
