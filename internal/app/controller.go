package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync/atomic"
	"time"

	"shockdock/pkg/ds4"
	"shockdock/pkg/vigembus"
)

const idleDisconnectTimeout = defaultIdleDisconnectMinutes * time.Minute

type DeviceController interface {
	Select(string) error
	Disconnect(string) error
	SetIdleDisconnectMinutes(int)
	SetXbox360(uint64, xbox360Target) error
	Call(string) error
	Vibrate(string, byte, byte, time.Duration) error
	Subscribe() (<-chan ControllerSnapshot, func())
	StatusEvents() <-chan controllerStatus
	Close() error
}

type ControllerSnapshot struct {
	Devices   []ds4.DeviceInfo
	Selected  string
	Connected bool
	Input     ds4.InputState
	Error     string
}

type controllerStatus struct {
	Selected     string
	Connected    bool
	BatteryKnown bool
	Battery      int
	Charging     bool
	Full         bool
	XboxRevision uint64
	XboxEnabled  bool
	XboxError    string
}

var (
	errControllerClosed       = errors.New("手柄控制器已关闭")
	errControllerBusy         = errors.New("操作过于频繁，请稍后重试")
	errControllerDisconnected = errors.New("手柄未连接")
)

type nativeControllerBackend struct{}

func (nativeControllerBackend) Enumerate() ([]ds4.DeviceInfo, error) {
	return ds4.Discover()
}

func (nativeControllerBackend) Open(ctx context.Context, info ds4.DeviceInfo) (gamepad, error) {
	return ds4.Open(ctx, info)
}

func (nativeControllerBackend) Disconnect(info ds4.DeviceInfo) error {
	return ds4.Disconnect(info)
}

func (nativeControllerBackend) WatchDeviceChanges() (<-chan struct{}, func() error, error) {
	return ds4.WatchDeviceChanges()
}

type backend interface {
	Enumerate() ([]ds4.DeviceInfo, error)
	Open(context.Context, ds4.DeviceInfo) (gamepad, error)
	Disconnect(ds4.DeviceInfo) error
}

type gamepad interface {
	Inputs() <-chan ds4.InputState
	Vibrate(context.Context, byte, byte) error
	Err() error
	Close() error
}

type command struct {
	id         string
	selectID   bool
	disconnect bool
	left       byte
	right      byte
	duration   time.Duration
}

type uiSubscription struct {
	updates chan ControllerSnapshot
}

type DS4Controller struct {
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	statuses    chan controllerStatus
	ui          atomic.Pointer[uiSubscription]
	uiChanges   chan struct{}
	commands    chan command
	xboxChanges chan xbox360Change
	closeErr    error
	idleTimeout atomic.Int64
}

func NewController(ctx context.Context) *DS4Controller {
	return newController(ctx, nativeControllerBackend{}, time.Second)
}

func newController(ctx context.Context, backend backend, interval time.Duration) *DS4Controller {
	ctx, cancel := context.WithCancel(ctx)
	m := &DS4Controller{
		ctx:         ctx,
		cancel:      cancel,
		done:        make(chan struct{}),
		statuses:    make(chan controllerStatus, 1),
		uiChanges:   make(chan struct{}, 1),
		commands:    make(chan command, 16),
		xboxChanges: make(chan xbox360Change),
	}
	go m.run(backend, interval)
	return m
}

// Subscribe replaces the current window subscription. The consumer stops
// reading when it unsubscribes.
func (m *DS4Controller) Subscribe() (<-chan ControllerSnapshot, func()) {
	subscription := &uiSubscription{updates: make(chan ControllerSnapshot, 1)}
	m.ui.Store(subscription)
	m.notifyUIChange()
	return subscription.updates, func() {
		if m.ui.CompareAndSwap(subscription, nil) {
			m.notifyUIChange()
		}
	}
}

func (m *DS4Controller) notifyUIChange() {
	select {
	case m.uiChanges <- struct{}{}:
	default:
	}
}

func (m *DS4Controller) StatusEvents() <-chan controllerStatus {
	return m.statuses
}

func (m *DS4Controller) Select(id string) error {
	return m.request(command{id: id, selectID: true})
}

func (m *DS4Controller) Disconnect(id string) error {
	return m.request(command{id: id, disconnect: true})
}

func (m *DS4Controller) SetIdleDisconnectMinutes(minutes int) {
	m.idleTimeout.Store(int64(time.Duration(minutes) * time.Minute))
}

// SetXbox360 transfers ownership once the controller receives the request.
func (m *DS4Controller) SetXbox360(revision uint64, target xbox360Target) error {
	select {
	case <-m.ctx.Done():
		return errControllerClosed
	case m.xboxChanges <- xbox360Change{revision: revision, target: target}:
		return nil
	}
}

func (m *DS4Controller) Call(id string) error {
	return m.Vibrate(id, 153, 153, time.Second)
}

func (m *DS4Controller) Vibrate(id string, left, right byte, duration time.Duration) error {
	if duration <= 0 {
		return errors.New("振动时长必须大于零")
	}
	return m.request(command{id: id, left: left, right: right, duration: duration})
}

func (m *DS4Controller) request(cmd command) error {
	if m.ctx.Err() != nil {
		return errControllerClosed
	}

	select {
	case <-m.ctx.Done():
		return errControllerClosed
	case m.commands <- cmd:
		return nil
	default:
		return errControllerBusy
	}
}

func (m *DS4Controller) Close() error {
	m.cancel()
	<-m.done
	return m.closeErr
}

type controllerSession struct {
	manager      *DS4Controller
	backend      backend
	devices      []ds4.DeviceInfo
	status       controllerStatus
	lastStatus   controllerStatus
	input        ds4.InputState
	inputErr     string
	ui           *uiSubscription
	lastUI       ControllerSnapshot
	uiTimer      *time.Timer
	uiTick       <-chan time.Time
	refreshAgain bool
	gamepad      gamepad
	info         ds4.DeviceInfo
	inputs       <-chan ds4.InputState
	lastInput    time.Time
	lastActive   time.Time
	suspended    map[string]bool
	vibrating    bool
	stopTimer    *time.Timer
	xboxTarget   xbox360Target
	xboxCancel   context.CancelFunc
	xboxFeedback <-chan xbox360Feedback
	xboxInput    vigembus.Report
	xboxSent     bool
	xboxPending  vigembus.Report
	xboxRetry    <-chan time.Time
	xboxTimer    *time.Timer
	xboxRumble   vigembus.Rumble
}

func (m *DS4Controller) run(backend backend, interval time.Duration) {
	defer close(m.done)
	defer close(m.statuses)

	s := &controllerSession{
		manager:   m,
		backend:   backend,
		stopTimer: time.NewTimer(time.Hour),
	}
	s.stopTimer.Stop()
	defer s.stopTimer.Stop()
	defer func() {
		if s.uiTimer != nil {
			s.uiTimer.Stop()
		}
		s.stopXboxRetry()
	}()
	if m.ctx.Err() != nil {
		return
	}

	var deviceChanges <-chan struct{}
	if watcher, ok := backend.(interface {
		WatchDeviceChanges() (<-chan struct{}, func() error, error)
	}); ok {
		changes, stop, err := watcher.WatchDeviceChanges()
		if err == nil {
			deviceChanges = changes
			defer func() {
				m.closeErr = errors.Join(m.closeErr, stop())
			}()
		}
	}
	checkTimer := time.NewTimer(interval)
	checkTimer.Stop()
	defer checkTimer.Stop()
	var check <-chan time.Time

	s.refresh()
	for {
		// Check connected devices for input timeout and idle disconnect.
		// Discovery itself needs a timer only when a notification or probe failed.
		if check == nil && (deviceChanges == nil || s.gamepad != nil || s.refreshAgain || len(s.suspended) != 0) {
			checkTimer.Reset(interval)
			check = checkTimer.C
		}
		select {
		case <-m.ctx.Done():
			m.closeErr = errors.Join(s.detach(), s.closeXbox360())
			return
		case <-deviceChanges:
			s.refresh()
		case <-check:
			check = nil
			now := time.Now()
			if s.gamepad != nil && now.Sub(s.lastInput) > 3*time.Second {
				s.detach()
				s.inputErr = "手柄输入超时，正在重连"
				s.refreshAgain = true
			}
			s.checkIdle(now)
			if deviceChanges == nil || s.refreshAgain || len(s.suspended) != 0 {
				s.refresh()
			}
			s.publish()
		case <-m.uiChanges:
			s.updateSubscription()
		case <-s.uiTick:
			s.uiTick = nil
			if s.uiChanged() {
				s.sendSnapshot()
			}
		case cmd := <-m.commands:
			s.handle(cmd)
		case change := <-m.xboxChanges:
			s.changeXbox360(change)
		case feedback := <-s.xboxFeedback:
			s.receiveXboxFeedback(feedback)
		case <-s.xboxRetry:
			s.retryXbox360Input()
		case input, ok := <-s.inputs:
			if ok {
				s.receive(input)
			} else {
				s.readFailed()
			}
		case <-s.stopTimer.C:
			s.vibrating = false
			s.applyGameRumble()
			s.publish()
		}
	}
}

func (s *controllerSession) refresh() {
	devices, err := s.backend.Enumerate()
	if err != nil && len(devices) == 0 {
		s.inputErr = fmt.Sprintf("发现手柄失败：%v", err)
		s.refreshAgain = true
		s.publish()
		return
	}

	for path := range s.suspended {
		if !slices.ContainsFunc(devices, func(info ds4.DeviceInfo) bool {
			return info.Path == path
		}) {
			delete(s.suspended, path)
		}
	}
	devices = slices.DeleteFunc(devices, func(info ds4.DeviceInfo) bool {
		return s.suspended[info.Path]
	})
	s.refreshAgain = err != nil || slices.ContainsFunc(devices, func(info ds4.DeviceInfo) bool {
		return info.Serial == ""
	})
	devices = preferredDevices(devices)
	if !slices.Equal(s.devices, devices) {
		s.devices = devices
	}
	var selected ds4.DeviceInfo
	for _, info := range s.devices {
		if info.ID == s.status.Selected {
			selected = info
			break
		}
	}
	if selected.ID == "" && len(s.devices) > 0 {
		selected = s.devices[0]
	}

	if selected.ID != s.status.Selected || (s.gamepad != nil && selected.Path != s.info.Path) {
		s.detach()
		s.status.Selected = selected.ID
	}
	if selected.ID != "" && s.gamepad == nil {
		s.attach(selected)
	}
	s.publish()
}

func preferredDevices(devices []ds4.DeviceInfo) []ds4.DeviceInfo {
	if len(devices) < 2 {
		return devices
	}
	byID := make(map[string]ds4.DeviceInfo)
	for _, info := range devices {
		previous, exists := byID[info.ID]
		if !exists || (previous.Connection != ds4.USB && info.Connection == ds4.USB) {
			byID[info.ID] = info
		}
	}

	result := make([]ds4.DeviceInfo, 0, len(byID))
	for _, info := range byID {
		result = append(result, info)
	}
	slices.SortFunc(result, func(a, b ds4.DeviceInfo) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return result
}

func (s *controllerSession) attach(info ds4.DeviceInfo) {
	connection, err := s.backend.Open(s.manager.ctx, info)
	if err != nil {
		s.refreshAgain = true
		s.inputErr = fmt.Sprintf("连接手柄失败：%v", err)
		return
	}

	s.gamepad = connection
	s.info = info
	s.inputErr = ""
	s.lastInput = time.Now()
	s.lastActive = s.lastInput
	s.inputs = connection.Inputs()
}

func (s *controllerSession) detach() error {
	s.stopTimer.Stop()
	var stopErr, closeErr error
	if s.gamepad != nil {
		if s.vibrating || s.xboxRumble != (vigembus.Rumble{}) {
			stopErr = s.writeRumble(0, 0)
		}
		s.inputs = nil
		closeErr = s.gamepad.Close()
		s.gamepad = nil
	}

	s.vibrating = false
	s.xboxRumble = vigembus.Rumble{}
	s.status.Connected = false
	s.input = ds4.InputState{}
	if s.manager.ctx.Err() == nil {
		s.submitXbox360(vigembus.Report{})
	}
	return errors.Join(stopErr, closeErr)
}

func (s *controllerSession) readFailed() {
	err := s.gamepad.Err()
	if err == nil {
		err = errControllerDisconnected
	}
	s.detach()
	s.inputErr = fmt.Sprintf("手柄已断开：%v", err)
	s.refreshAgain = true
	s.publish()
}

func (s *controllerSession) receive(input ds4.InputState) {
	s.lastInput = time.Now()
	if s.info.Connection == ds4.Bluetooth && (input.PowerConnected || activeInput(input)) {
		s.lastActive = s.lastInput
	}
	if s.status.Connected && input == s.input {
		return
	}
	if s.xboxTarget != nil && (!s.status.Connected || !sameXboxInput(s.input, input)) {
		s.submitXbox360(xbox360Report(input))
	}
	s.input = input
	s.status.Connected = true
	s.publish()
}

func (s *controllerSession) handle(cmd command) {
	if cmd.disconnect {
		if s.gamepad == nil || !s.status.Connected || cmd.id != s.status.Selected {
			s.inputErr = errControllerDisconnected.Error()
		} else {
			s.disconnect()
		}
		s.publish()
		return
	}
	if cmd.selectID {
		for _, info := range s.devices {
			if info.ID == cmd.id {
				if cmd.id != s.status.Selected || s.gamepad == nil {
					s.detach()
					s.status.Selected = cmd.id
					s.attach(info)
				}
				s.publish()
				return
			}
		}
		s.inputErr = "所选手柄已断开"
	} else if s.gamepad == nil || !s.status.Connected || cmd.id != s.status.Selected {
		s.inputErr = errControllerDisconnected.Error()
	} else {
		s.lastActive = time.Now()
		s.vibrating = true
		s.stopTimer.Reset(cmd.duration)
		if err := s.writeRumble(cmd.left, cmd.right); err != nil {
			s.inputErr = fmt.Sprintf("振动失败：%v", err)
		} else {
			s.inputErr = ""
		}
	}
	s.publish()
}

func activeInput(input ds4.InputState) bool {
	if input.Buttons != 0 || input.LeftTrigger > 0.05 || input.RightTrigger > 0.05 {
		return true
	}
	if math.Hypot(input.LeftStick.X, input.LeftStick.Y) > 0.12 || math.Hypot(input.RightStick.X, input.RightStick.Y) > 0.12 {
		return true
	}
	return input.Touches[0].Active || input.Touches[1].Active
}

func (s *controllerSession) checkIdle(now time.Time) {
	if s.gamepad == nil || !s.status.Connected || s.info.Connection != ds4.Bluetooth || s.input.PowerConnected {
		return
	}
	timeout := time.Duration(s.manager.idleTimeout.Load())
	if timeout == 0 {
		timeout = idleDisconnectTimeout
	}
	if now.Sub(s.lastActive) >= timeout {
		s.disconnect()
	}
}

func (s *controllerSession) disconnect() {
	if s.info.Connection != ds4.Bluetooth {
		s.inputErr = "仅支持主动断开蓝牙手柄"
		return
	}
	if s.vibrating {
		if err := s.writeRumble(0, 0); err == nil {
			s.vibrating = false
			s.stopTimer.Stop()
		}
	}
	if err := s.backend.Disconnect(s.info); err != nil {
		s.inputErr = fmt.Sprintf("断开手柄失败：%v", err)
		s.lastActive = time.Now()
		return
	}
	if s.suspended == nil {
		s.suspended = make(map[string]bool)
	}
	s.suspended[s.info.Path] = true
	err := s.detach()
	s.status.Selected = ""
	s.inputErr = ""
	if err != nil {
		s.inputErr = fmt.Sprintf("释放手柄连接失败：%v", err)
	}
	s.refresh()
}

func (s *controllerSession) writeRumble(left, right byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	return s.gamepad.Vibrate(ctx, left, right)
}

func (s *controllerSession) publish() {
	s.status.BatteryKnown = s.input.BatteryKnown
	s.status.Battery = s.input.BatteryPercent
	s.status.Charging = s.input.Charging
	s.status.Full = s.input.Full
	if s.status != s.lastStatus {
		s.lastStatus = s.status
		sendLatest(s.manager.statuses, s.status)
	}

	if s.ui != nil && s.ui == s.manager.ui.Load() && s.uiTick == nil && s.uiChanged() {
		if s.uiTimer == nil {
			s.uiTimer = time.NewTimer(time.Second / 60)
		} else {
			s.uiTimer.Reset(time.Second / 60)
		}
		s.uiTick = s.uiTimer.C
	}
}

func (s *controllerSession) updateSubscription() {
	subscription := s.manager.ui.Load()
	if subscription == s.ui {
		return
	}
	if s.uiTimer != nil {
		s.uiTimer.Stop()
	}
	s.uiTick = nil
	s.ui = subscription
	s.lastUI = ControllerSnapshot{}
	if subscription != nil {
		s.sendSnapshot()
	}
}

func (s *controllerSession) uiChanged() bool {
	return s.status.Selected != s.lastUI.Selected || s.status.Connected != s.lastUI.Connected ||
		s.inputErr != s.lastUI.Error || visibleInput(s.input) != visibleInput(s.lastUI.Input) ||
		!slices.Equal(s.devices, s.lastUI.Devices)
}

func visibleInput(input ds4.InputState) ds4.InputState {
	input.PowerConnected = false
	for i, point := range input.Touches {
		if !point.Active {
			input.Touches[i] = ds4.TouchPoint{}
		}
	}
	return input
}

func (s *controllerSession) sendSnapshot() {
	if s.ui == nil || s.ui != s.manager.ui.Load() {
		return
	}
	// Device lists are replaced on discovery and are read-only to subscribers.
	s.lastUI = ControllerSnapshot{
		Devices:   s.devices,
		Selected:  s.status.Selected,
		Connected: s.status.Connected,
		Input:     s.input,
		Error:     s.inputErr,
	}
	sendLatest(s.ui.updates, s.lastUI)
}

// sendLatest replaces the pending value in a single-producer, one-slot channel.
func sendLatest[T any](updates chan T, value T) {
	select {
	case updates <- value:
	default:
		select {
		case <-updates:
		default:
		}
		updates <- value
	}
}
