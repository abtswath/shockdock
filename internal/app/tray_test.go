package app

import (
	"testing"

	"shockdock/pkg/ds4"
)

func TestBatteryStatus(t *testing.T) {
	a, _ := testApp()
	cases := []struct {
		connected bool
		input     ds4.InputState
		want      string
	}{
		{false, ds4.InputState{BatteryKnown: true, BatteryPercent: 65}, "手柄未连接"},
		{true, ds4.InputState{}, "电量未知"},
		{true, ds4.InputState{BatteryKnown: true, BatteryPercent: 20}, "电量：20%"},
		{true, ds4.InputState{BatteryKnown: true, BatteryPercent: 15, Charging: true}, "电量：15% · 充电中"},
		{true, ds4.InputState{BatteryKnown: true, BatteryPercent: 100, Full: true}, "电量：100% · 已充满"},
	}
	for _, test := range cases {
		a.state.Connected = test.connected
		a.state.Input = test.input
		if got := a.batteryStatus(); got != test.want {
			t.Errorf("battery status: %q, want %q", got, test.want)
		}
	}
}

func TestLowBatteryWarning(t *testing.T) {
	a, _ := testApp()
	a.state.Input.BatteryPercent = 21
	if a.shouldWarnLowBattery() {
		t.Fatal("warned above threshold")
	}
	a.state.Input.BatteryPercent = 20
	if !a.shouldWarnLowBattery() {
		t.Fatal("missing low battery warning")
	}
	for _, percent := range []int{20, 15, 5} {
		a.state.Input.BatteryPercent = percent
		if a.shouldWarnLowBattery() {
			t.Fatal("repeated low battery warning")
		}
	}
	a.state.Connected = false
	a.shouldWarnLowBattery()
	a.state.Connected = true
	if a.shouldWarnLowBattery() {
		t.Fatal("reconnecting repeated the warning")
	}
	a.state.Selected = "b"
	if !a.shouldWarnLowBattery() {
		t.Fatal("second device did not get its own warning")
	}
	a.state.Selected = "a"
	a.state.Input.BatteryPercent = 50
	a.shouldWarnLowBattery()
	a.state.Input.BatteryPercent = 15
	if !a.shouldWarnLowBattery() {
		t.Fatal("battery recovery did not rearm the warning")
	}
}

func TestLowBatteryWarningRequiresKnownDevice(t *testing.T) {
	for _, mode := range []string{"disconnected", "unknown", "unselected"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := testApp()
			a.state.Input.BatteryPercent = 15
			switch mode {
			case "disconnected":
				a.state.Connected = false
			case "unknown":
				a.state.Input.BatteryKnown = false
			case "unselected":
				a.state.Selected = ""
			}
			if a.shouldWarnLowBattery() {
				t.Fatal("unexpected warning")
			}
		})
	}
}

func TestLowBatteryWhileCharging(t *testing.T) {
	a, _ := testApp()
	a.state.Input.BatteryPercent = 20
	a.state.Input.Charging = true
	if !a.shouldWarnLowBattery() {
		t.Fatal("missing warning at the threshold while charging")
	}
}
