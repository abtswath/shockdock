package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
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
	Events() <-chan ControllerSnapshot
	Close() error
}

type ControllerSnapshot struct {
	Devices      []ds4.DeviceInfo
	Selected     string
	Connected    bool
	Input        ds4.InputState
	Error        string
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
	return ds4.Enumerate()
}

func (nativeControllerBackend) Open(ctx context.Context, info ds4.DeviceInfo) (gamepad, error) {
	return ds4.Open(ctx, info)
}

func (nativeControllerBackend) Disconnect(info ds4.DeviceInfo) error {
	return ds4.Disconnect(info)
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

type reading struct {
	generation uint64
	input      ds4.InputState
	err        error
}

type DS4Controller struct {
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	updates     chan ControllerSnapshot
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
		updates:     make(chan ControllerSnapshot, 1),
		commands:    make(chan command, 16),
		xboxChanges: make(chan xbox360Change),
	}
	go m.run(backend, interval)
	return m
}

func (m *DS4Controller) Events() <-chan ControllerSnapshot {
	return m.updates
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
	snapshot     ControllerSnapshot
	last         ControllerSnapshot
	published    bool
	gamepad      gamepad
	info         ds4.DeviceInfo
	cancelRead   context.CancelFunc
	readings     chan reading
	generation   uint64
	lastInput    time.Time
	lastActive   time.Time
	suspended    map[string]bool
	vibrating    bool
	stopTimer    *time.Timer
	xboxTarget   xbox360Target
	xboxCancel   context.CancelFunc
	xboxFeedback <-chan xbox360Feedback
	xboxInput    vigembus.Report
	xboxPending  vigembus.Report
	xboxRetry    <-chan time.Time
	xboxRumble   vigembus.Rumble
}

func (m *DS4Controller) run(backend backend, interval time.Duration) {
	defer close(m.done)
	defer close(m.updates)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	s := &controllerSession{
		manager:   m,
		backend:   backend,
		readings:  make(chan reading, 32),
		stopTimer: time.NewTimer(time.Hour),
	}
	s.stopTimer.Stop()
	defer s.stopTimer.Stop()
	if m.ctx.Err() != nil {
		return
	}
	s.publish()
	s.refresh()

	for {
		select {
		case <-m.ctx.Done():
			m.closeErr = errors.Join(s.detach(), s.closeXbox360())
			return
		case <-ticker.C:
			if s.gamepad != nil && time.Since(s.lastInput) > 3*time.Second {
				s.detach()
				s.snapshot.Error = "手柄输入超时，正在重连"
			}
			s.checkIdle(time.Now())
			s.refresh()
		case cmd := <-m.commands:
			s.handle(cmd)
		case change := <-m.xboxChanges:
			s.changeXbox360(change)
		case feedback := <-s.xboxFeedback:
			s.receiveXboxFeedback(feedback)
		case <-s.xboxRetry:
			s.retryXbox360Input()
		case input := <-s.readings:
			s.receive(input)
		case <-s.stopTimer.C:
			s.vibrating = false
			s.applyGameRumble()
			s.publish()
		}
	}
}

func (s *controllerSession) refresh() {
	devices, err := s.backend.Enumerate()
	if err != nil {
		s.snapshot.Error = fmt.Sprintf("发现手柄失败：%v", err)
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
	s.snapshot.Devices = preferredDevices(devices)
	var selected ds4.DeviceInfo
	for _, info := range s.snapshot.Devices {
		if info.ID == s.snapshot.Selected {
			selected = info
			break
		}
	}
	if selected.ID == "" && len(s.snapshot.Devices) > 0 {
		selected = s.snapshot.Devices[0]
	}

	if selected.ID != s.snapshot.Selected || (s.gamepad != nil && selected.Path != s.info.Path) {
		s.detach()
		s.snapshot.Selected = selected.ID
	}
	if selected.ID != "" && s.gamepad == nil {
		s.attach(selected)
	}
	s.publish()
}

func preferredDevices(devices []ds4.DeviceInfo) []ds4.DeviceInfo {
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
	sort.Slice(result, func(i, j int) bool {
		return result[i].ID < result[j].ID
	})
	return result
}

func (s *controllerSession) attach(info ds4.DeviceInfo) {
	ctx, cancel := context.WithCancel(s.manager.ctx)
	connection, err := s.backend.Open(ctx, info)
	if err != nil {
		cancel()
		s.snapshot.Error = fmt.Sprintf("连接手柄失败：%v", err)
		return
	}

	s.gamepad = connection
	s.info = info
	s.snapshot.Error = ""
	s.lastInput = time.Now()
	s.lastActive = s.lastInput
	s.generation++
	s.cancelRead = cancel
	generation := s.generation

	go func() {
		for {
			var value reading
			select {
			case input, ok := <-connection.Inputs():
				value = reading{generation: generation, input: input}
				if !ok {
					value.err = connection.Err()
					if value.err == nil {
						value.err = errControllerDisconnected
					}
				}
			case <-ctx.Done():
				return
			}
			select {
			case s.readings <- value:
			case <-ctx.Done():
				return
			}
			if value.err != nil {
				return
			}
		}
	}()
}

func (s *controllerSession) detach() error {
	s.stopTimer.Stop()
	var stopErr, closeErr error
	if s.gamepad != nil {
		if s.vibrating || s.xboxRumble != (vigembus.Rumble{}) {
			stopErr = s.writeRumble(0, 0)
		}
		s.cancelRead()
		closeErr = s.gamepad.Close()
		s.gamepad = nil
	}

	s.generation++
	s.vibrating = false
	s.xboxRumble = vigembus.Rumble{}
	s.snapshot.Connected = false
	s.snapshot.Input = ds4.InputState{}
	if s.manager.ctx.Err() == nil {
		s.submitXbox360(vigembus.Report{})
	}
	return errors.Join(stopErr, closeErr)
}

func (s *controllerSession) receive(input reading) {
	if input.generation != s.generation || s.gamepad == nil {
		return
	}
	if input.err != nil {
		s.detach()
		s.snapshot.Error = fmt.Sprintf("手柄已断开：%v", input.err)
		s.publish()
		return
	}

	s.lastInput = time.Now()
	if input.input.PowerConnected || activeInput(input.input) {
		s.lastActive = s.lastInput
	}
	s.snapshot.Input = input.input
	s.snapshot.Connected = true
	if s.xboxTarget != nil {
		s.submitXbox360(xbox360Report(input.input))
	}
	s.publish()
}

func (s *controllerSession) handle(cmd command) {
	if cmd.disconnect {
		if s.gamepad == nil || !s.snapshot.Connected || cmd.id != s.snapshot.Selected {
			s.snapshot.Error = errControllerDisconnected.Error()
		} else {
			s.disconnect()
		}
		s.publish()
		return
	}
	if cmd.selectID {
		for _, info := range s.snapshot.Devices {
			if info.ID == cmd.id {
				if cmd.id != s.snapshot.Selected || s.gamepad == nil {
					s.detach()
					s.snapshot.Selected = cmd.id
					s.attach(info)
				}
				s.publish()
				return
			}
		}
		s.snapshot.Error = "所选手柄已断开"
	} else if s.gamepad == nil || !s.snapshot.Connected || cmd.id != s.snapshot.Selected {
		s.snapshot.Error = errControllerDisconnected.Error()
	} else {
		s.lastActive = time.Now()
		s.vibrating = true
		s.stopTimer.Reset(cmd.duration)
		if err := s.writeRumble(cmd.left, cmd.right); err != nil {
			s.snapshot.Error = fmt.Sprintf("振动失败：%v", err)
		} else {
			s.snapshot.Error = ""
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
	if s.gamepad == nil || !s.snapshot.Connected || s.info.Connection != ds4.Bluetooth || s.snapshot.Input.PowerConnected {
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
		s.snapshot.Error = "仅支持主动断开蓝牙手柄"
		return
	}
	if s.vibrating {
		if err := s.writeRumble(0, 0); err == nil {
			s.vibrating = false
			s.stopTimer.Stop()
		}
	}
	if err := s.backend.Disconnect(s.info); err != nil {
		s.snapshot.Error = fmt.Sprintf("断开手柄失败：%v", err)
		s.lastActive = time.Now()
		return
	}
	if s.suspended == nil {
		s.suspended = make(map[string]bool)
	}
	s.suspended[s.info.Path] = true
	err := s.detach()
	s.snapshot.Selected = ""
	s.snapshot.Error = ""
	if err != nil {
		s.snapshot.Error = fmt.Sprintf("释放手柄连接失败：%v", err)
	}
	s.refresh()
}

func (s *controllerSession) writeRumble(left, right byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	return s.gamepad.Vibrate(ctx, left, right)
}

func (s *controllerSession) publish() {
	value := s.snapshot
	if s.published && s.last.Selected == value.Selected && s.last.Connected == value.Connected &&
		s.last.Input == value.Input && s.last.Error == value.Error && s.last.XboxRevision == value.XboxRevision &&
		s.last.XboxEnabled == value.XboxEnabled && s.last.XboxError == value.XboxError && slices.Equal(s.last.Devices, value.Devices) {
		return
	}
	value.Devices = slices.Clone(value.Devices)
	s.last = value
	s.published = true

	select {
	case s.manager.updates <- value:
	default:
		select {
		case <-s.manager.updates:
		default:
		}
		s.manager.updates <- value
	}
}
