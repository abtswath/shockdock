package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"shockdock/pkg/ds4"
)

func TestIdleInput(t *testing.T) {
	for _, input := range []ds4.InputState{
		{Valid: true},
		{Valid: true, BatteryKnown: true, BatteryPercent: 15},
		{Valid: true, LeftStick: ds4.Stick{X: 0.03, Y: -0.04}, RightTrigger: 0.01},
	} {
		if activeInput(input) {
			t.Fatalf("idle/drifting input counted as activity: %+v", input)
		}
	}
	for _, input := range []ds4.InputState{
		{Buttons: ds4.Cross},
		{Buttons: ds4.PS},
		{LeftTrigger: 0.5},
		{RightStick: ds4.Stick{X: 0.5}},
		{Touches: [2]ds4.TouchPoint{{Active: true}}},
	} {
		if !activeInput(input) {
			t.Fatalf("user activity ignored: %+v", input)
		}
	}
}

func idleSession(t *testing.T) (*controllerSession, *fakeBackend, *fakeDevice) {
	t.Helper()
	b := &fakeBackend{opened: make(chan *fakeDevice, 16)}
	info := controllerInfo("a", "bt-a", ds4.Bluetooth)
	b.setDevices(info)
	s := &controllerSession{
		manager:   &DS4Controller{ctx: context.Background(), updates: make(chan ControllerSnapshot, 1)},
		backend:   b,
		snapshot:  ControllerSnapshot{Devices: []ds4.DeviceInfo{info}, Selected: "a"},
		readings:  make(chan reading, 32),
		stopTimer: time.NewTimer(time.Hour),
	}
	s.stopTimer.Stop()
	s.attach(info)
	d := waitFor(t, b.opened)
	s.receive(reading{generation: s.generation, input: ds4.InputState{Valid: true}})
	t.Cleanup(func() { s.detach() })
	return s, b, d
}

func TestIdleDisconnectAndReconnect(t *testing.T) {
	s, b, d := idleSession(t)
	now := time.Now()
	s.lastActive = now.Add(-idleDisconnectTimeout)
	s.receive(reading{generation: s.generation, input: ds4.InputState{Valid: true}})
	s.checkIdle(now)
	if len(b.disconnected) != 1 || s.gamepad != nil || s.snapshot.Connected || s.snapshot.Selected != "" {
		t.Fatalf("idle disconnect failed: %+v, requests: %+v", s.snapshot, b.disconnected)
	}
	select {
	case <-d.closed:
	default:
		t.Fatal("disconnect did not close the HID session")
	}
	for range 3 {
		s.refresh()
	}
	if s.gamepad != nil || len(b.opened) != 0 {
		t.Fatal("stale enumeration reopened a deliberately disconnected device")
	}
	b.setDevices()
	s.refresh()
	b.setDevices(controllerInfo("a", "bt-a", ds4.Bluetooth))
	s.refresh()
	if s.gamepad == nil || len(b.opened) != 1 {
		t.Fatal("a returning device could not reconnect")
	}
}

func TestIdleDisconnectUsesSelectedTimeout(t *testing.T) {
	s, b, _ := idleSession(t)
	now := time.Now()
	s.lastActive = now.Add(-5 * time.Minute)
	s.manager.SetIdleDisconnectMinutes(10)
	s.checkIdle(now)
	if len(b.disconnected) != 0 {
		t.Fatal("disconnected before the configured timeout")
	}
	s.manager.SetIdleDisconnectMinutes(5)
	s.checkIdle(now)
	if len(b.disconnected) != 1 {
		t.Fatal("did not apply the shortened timeout")
	}
}

func TestIdleDisconnectSkipsActivePoweredAndUSB(t *testing.T) {
	for _, mode := range []string{"button", "stick", "touch", "powered", "usb"} {
		t.Run(mode, func(t *testing.T) {
			s, b, _ := idleSession(t)
			s.lastActive = time.Now().Add(-idleDisconnectTimeout)
			input := ds4.InputState{Valid: true}
			switch mode {
			case "button":
				input.Buttons = ds4.Cross
			case "stick":
				input.LeftStick.X = 0.5
			case "touch":
				input.Touches[1].Active = true
			case "powered":
				input.PowerConnected = true
			case "usb":
				s.info.Connection = ds4.USB
			}
			s.receive(reading{generation: s.generation, input: input})
			s.checkIdle(time.Now())
			if len(b.disconnected) != 0 || s.gamepad == nil {
				t.Fatal("active/powered/USB controller was disconnected")
			}
		})
	}
}

func TestDisconnectFailurePreservesConnection(t *testing.T) {
	s, b, _ := idleSession(t)
	b.disconnectErr = errors.New("radio failure")
	s.lastActive = time.Now().Add(-idleDisconnectTimeout)
	s.checkIdle(time.Now())
	if s.gamepad == nil || !s.snapshot.Connected || s.snapshot.Error == "" {
		t.Fatal("failed disconnect dropped the active session or hid the error")
	}
	s.checkIdle(time.Now().Add(time.Second))
	if len(b.disconnected) != 1 {
		t.Fatal("failed idle disconnect retried immediately")
	}
}

func TestStaleDisconnectCannotTargetNewSelection(t *testing.T) {
	s, b, _ := idleSession(t)
	s.handle(command{id: "old-device", disconnect: true})
	if len(b.disconnected) != 0 || !s.snapshot.Connected {
		t.Fatal("stale disconnect reached the active device")
	}
	s.handle(command{id: "a", disconnect: true})
	if len(b.disconnected) != 1 || s.snapshot.Connected {
		t.Fatal("manual disconnect did not reach the selected device")
	}
}
