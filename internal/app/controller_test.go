package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shockdock/pkg/ds4"
)

type fakeBackend struct {
	mu            sync.Mutex
	devices       []ds4.DeviceInfo
	openErr       error
	opened        chan *fakeDevice
	disconnected  []ds4.DeviceInfo
	disconnectErr error
}

func (b *fakeBackend) Enumerate() ([]ds4.DeviceInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.devices), nil
}

func (b *fakeBackend) Open(ctx context.Context, info ds4.DeviceInfo) (gamepad, error) {
	b.mu.Lock()
	err := b.openErr
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	d := &fakeDevice{
		info:   info,
		input:  make(chan ds4.InputState, 16),
		output: make(chan []byte, 16),
		closed: make(chan struct{}),
	}
	b.opened <- d
	return d, nil
}

func (b *fakeBackend) setDevices(devices ...ds4.DeviceInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.devices = devices
}

func (b *fakeBackend) Disconnect(info ds4.DeviceInfo) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.disconnected = append(b.disconnected, info)
	return b.disconnectErr
}

type fakeDevice struct {
	info       ds4.DeviceInfo
	input      chan ds4.InputState
	output     chan []byte
	closed     chan struct{}
	once       sync.Once
	mu         sync.Mutex
	failWrites int
	readErr    error
}

func (d *fakeDevice) Inputs() <-chan ds4.InputState {
	return d.input
}

func (d *fakeDevice) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.readErr
}

func (d *fakeDevice) disconnect(err error) {
	d.mu.Lock()
	d.readErr = err
	d.mu.Unlock()
	close(d.input)
}

func (d *fakeDevice) Vibrate(ctx context.Context, left, right byte) error {
	report := ds4.RumbleReport(d.info.Connection, left, right)
	d.output <- slices.Clone(report)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failWrites > 0 {
		d.failWrites--
		return errors.New("test write failure")
	}
	return nil
}

func (d *fakeDevice) Close() error {
	d.once.Do(func() {
		close(d.closed)
	})
	return nil
}

func controllerInfo(id, path string, connection ds4.Connection) ds4.DeviceInfo {
	return ds4.DeviceInfo{ID: id, Path: path, Name: "DualShock 4", Serial: id, Connection: connection}
}

func waitFor[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case value, ok := <-channel:
		if !ok {
			t.Fatal("channel closed unexpectedly")
		}
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("timed out")
		var zero T
		return zero
	}
}

func awaitSnapshot(t *testing.T, manager *DS4Controller, predicate func(ControllerSnapshot) bool) ControllerSnapshot {
	t.Helper()
	updates, unsubscribe := manager.Subscribe()
	defer unsubscribe()
	return awaitUpdate(t, updates, predicate)
}

func awaitUpdate(t *testing.T, updates <-chan ControllerSnapshot, predicate func(ControllerSnapshot) bool) ControllerSnapshot {
	t.Helper()
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case snapshot, ok := <-updates:
			if !ok {
				t.Fatal("manager closed unexpectedly")
			}
			if predicate(snapshot) {
				return snapshot
			}
		case <-timeout.C:
			t.Fatal("timed out waiting for snapshot")
			return ControllerSnapshot{}
		}
	}
}

func TestManagerSwitchAndShutdown(t *testing.T) {
	b := &fakeBackend{opened: make(chan *fakeDevice, 16)}
	b.setDevices(controllerInfo("a", "usb-a", ds4.USB), controllerInfo("b", "usb-b", ds4.USB))
	m := newController(context.Background(), b, time.Hour)
	t.Cleanup(func() { m.Close() })
	a := waitFor(t, b.opened)
	input := ds4.InputState{Valid: true, Buttons: ds4.Cross}
	a.input <- input
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Selected == "a" && s.Connected && s.Input.Pressed(ds4.Cross) })

	if err := m.Vibrate("a", 100, 20, time.Second); err != nil {
		t.Fatal(err)
	}
	if report := waitFor(t, a.output); report[4] != 20 || report[5] != 100 {
		t.Fatalf("wrong motor routing: %x", report)
	}
	if err := m.Select("b"); err != nil {
		t.Fatal(err)
	}
	if stop := waitFor(t, a.output); stop[4] != 0 || stop[5] != 0 {
		t.Fatal("switch did not stop previous controller")
	}
	other := waitFor(t, b.opened)
	select {
	case <-a.closed:
	default:
		t.Fatal("previous controller was not closed")
	}
	switching := awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Selected == "b" })
	if switching.Connected || switching.Input.Valid || switching.Input.Buttons != 0 {
		t.Fatal("switch retained old controller input")
	}
	other.input <- ds4.InputState{Valid: true}
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Connected })

	m.Vibrate("a", 255, 255, time.Second)
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Error == errControllerDisconnected.Error() })
	select {
	case <-other.output:
		t.Fatal("stale action reached the new controller")
	default:
	}

	m.Call("b")
	if report := waitFor(t, other.output); report[4] != 153 || report[5] != 153 {
		t.Fatalf("call strength: %x", report)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if stop := waitFor(t, other.output); stop[4] != 0 || stop[5] != 0 {
		t.Fatal("shutdown did not stop vibration")
	}
	if err := m.Select("a"); !errors.Is(err, errControllerClosed) {
		t.Fatalf("request after close: %v", err)
	}
}

func TestHotplugUSBPreferenceAndReconnect(t *testing.T) {
	b := &fakeBackend{opened: make(chan *fakeDevice, 16)}
	usb := controllerInfo("a", "usb-a", ds4.USB)
	bt := controllerInfo("a", "bt-a", ds4.Bluetooth)
	other := controllerInfo("b", "usb-b", ds4.USB)
	b.setDevices(bt, usb, other)
	m := newController(context.Background(), b, 10*time.Millisecond)
	t.Cleanup(func() { m.Close() })
	first := waitFor(t, b.opened)
	if first.info.Path != "usb-a" {
		t.Fatal("ds4.USB must take precedence over ds4.Bluetooth for the same serial")
	}
	first.input <- ds4.InputState{Valid: true}
	snapshot := awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Connected })
	if len(snapshot.Devices) != 2 {
		t.Fatalf("duplicate physical devices: %+v", snapshot.Devices)
	}

	b.setDevices(bt, other)
	second := waitFor(t, b.opened)
	if second.info.Path != "bt-a" {
		t.Fatal("did not fall back to ds4.Bluetooth")
	}
	second.input <- ds4.InputState{Valid: true}
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Selected == "a" && s.Connected })

	b.setDevices(other)
	third := waitFor(t, b.opened)
	if third.info.ID != "b" {
		t.Fatal("did not select the remaining controller")
	}
	third.input <- ds4.InputState{Valid: true}
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Selected == "b" && s.Connected })

	third.disconnect(errors.New("read failed"))
	reconnected := waitFor(t, b.opened)
	reconnected.input <- ds4.InputState{Valid: true}
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Selected == "b" && s.Connected && s.Error == "" })

	b.setDevices()
	snapshot = awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Selected == "" })
	if snapshot.Connected || snapshot.Input.Valid || len(snapshot.Devices) != 0 {
		t.Fatalf("unplug did not clear state: %+v", snapshot)
	}
}

func TestVibrationReplacesStopDeadline(t *testing.T) {
	b := &fakeBackend{opened: make(chan *fakeDevice, 4)}
	b.setDevices(controllerInfo("a", "a", ds4.USB))
	m := newController(context.Background(), b, time.Hour)
	t.Cleanup(func() { m.Close() })
	d := waitFor(t, b.opened)
	d.input <- ds4.InputState{Valid: true}
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Connected })

	m.Vibrate("a", 1, 0, 100*time.Millisecond)
	waitFor(t, d.output)
	m.Vibrate("a", 0, 2, 350*time.Millisecond)
	waitFor(t, d.output)
	select {
	case report := <-d.output:
		t.Fatalf("old timer stopped replacement vibration: %x", report)
	case <-time.After(180 * time.Millisecond):
	}
	if stop := waitFor(t, d.output); stop[4] != 0 || stop[5] != 0 {
		t.Fatal("replacement vibration did not stop")
	}
}

func TestOpenFailureRetriesAndWriteFailureStops(t *testing.T) {
	b := &fakeBackend{opened: make(chan *fakeDevice, 4), openErr: errors.New("access denied")}
	b.setDevices(controllerInfo("a", "a", ds4.USB))
	m := newController(context.Background(), b, 10*time.Millisecond)
	t.Cleanup(func() { m.Close() })
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Error != "" && !s.Connected })
	b.mu.Lock()
	b.openErr = nil
	b.mu.Unlock()
	d := waitFor(t, b.opened)
	d.input <- ds4.InputState{Valid: true}
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Connected && s.Error == "" })

	d.mu.Lock()
	d.failWrites = 1
	d.mu.Unlock()
	m.Vibrate("a", 10, 20, 80*time.Millisecond)
	waitFor(t, d.output)
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Error != "" })
	if stop := waitFor(t, d.output); stop[4] != 0 || stop[5] != 0 {
		t.Fatal("failed initial write lost the stop deadline")
	}
}

func TestStaleReaderCannotOverwriteSelection(t *testing.T) {
	b := &fakeBackend{opened: make(chan *fakeDevice, 4)}
	b.setDevices(controllerInfo("a", "a", ds4.USB), controllerInfo("b", "b", ds4.USB))
	m := newController(context.Background(), b, time.Hour)
	t.Cleanup(func() { m.Close() })
	first := waitFor(t, b.opened)
	if err := m.Select("b"); err != nil {
		t.Fatal(err)
	}
	second := waitFor(t, b.opened)
	first.input <- ds4.InputState{Buttons: ds4.Cross}
	first.disconnect(errors.New("old controllerSession failed"))
	second.input <- ds4.InputState{Buttons: ds4.Square}
	state := awaitSnapshot(t, m, func(state ControllerSnapshot) bool { return state.Connected })
	if state.Selected != "b" || state.Input.Buttons != ds4.Square || state.Error != "" {
		t.Fatalf("stale channel affected the current device: %+v", state)
	}
}

func TestWindowSubscriptionResumesWithCurrentInput(t *testing.T) {
	b := &fakeBackend{opened: make(chan *fakeDevice, 4)}
	b.setDevices(controllerInfo("a", "a", ds4.USB))
	m := newController(context.Background(), b, time.Hour)
	t.Cleanup(func() { m.Close() })
	d := waitFor(t, b.opened)
	updates, unsubscribe := m.Subscribe()
	defer unsubscribe()
	d.input <- ds4.InputState{Valid: true, Buttons: ds4.Cross}
	awaitUpdate(t, updates, func(s ControllerSnapshot) bool { return s.Input.Pressed(ds4.Cross) })

	unsubscribe()
	want := ds4.InputState{
		Valid: true, Buttons: ds4.Square, BatteryKnown: true, BatteryPercent: 15,
		Touches: [2]ds4.TouchPoint{{Active: true, X: 200, Y: 400}},
	}
	d.input <- want
	for {
		status := waitFor(t, m.StatusEvents())
		if status.BatteryKnown && status.Battery == 15 {
			break
		}
	}
	select {
	case got := <-updates:
		t.Fatalf("unsubscribed window received an update: %+v", got)
	case <-d.closed:
		t.Fatal("closing the subscription disconnected the controller")
	case <-time.After(35 * time.Millisecond):
	}

	reopened, stop := m.Subscribe()
	defer stop()
	if got := waitFor(t, reopened); !got.Connected || got.Input != want {
		t.Fatalf("reopening used stale input: %+v", got)
	}
}

type notifyingBackend struct {
	fakeBackend
	changes chan struct{}
	seen    atomic.Int32
	stopped bool
}

func (b *notifyingBackend) Enumerate() ([]ds4.DeviceInfo, error) {
	b.seen.Add(1)
	return b.fakeBackend.Enumerate()
}

func (b *notifyingBackend) WatchDeviceChanges() (<-chan struct{}, func() error, error) {
	return b.changes, func() error {
		b.stopped = true
		return nil
	}, nil
}

func TestDeviceNotificationAvoidsRepeatedEnumeration(t *testing.T) {
	b := &notifyingBackend{
		fakeBackend: fakeBackend{opened: make(chan *fakeDevice, 4)},
		changes:     make(chan struct{}, 1),
	}
	m := newController(context.Background(), b, 10*time.Millisecond)
	t.Cleanup(func() { m.Close() })
	awaitSnapshot(t, m, func(ControllerSnapshot) bool { return true })
	time.Sleep(35 * time.Millisecond)
	if got := b.seen.Load(); got != 1 {
		t.Fatalf("idle discovery called %d times", got)
	}

	b.setDevices(controllerInfo("a", "a", ds4.USB))
	b.changes <- struct{}{}
	device := waitFor(t, b.opened)
	device.input <- ds4.InputState{Valid: true}
	awaitSnapshot(t, m, func(s ControllerSnapshot) bool { return s.Connected })
	time.Sleep(35 * time.Millisecond)
	if got := b.seen.Load(); got != 2 {
		t.Fatalf("connected controller was enumerated %d times", got)
	}
	if err := m.Close(); err != nil || !b.stopped {
		t.Fatalf("failed to release device notifications: %v", err)
	}
}
