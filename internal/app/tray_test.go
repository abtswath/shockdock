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
		a.status.Connected = test.connected
		a.status.BatteryKnown = test.input.BatteryKnown
		a.status.Battery = test.input.BatteryPercent
		a.status.Charging = test.input.Charging
		a.status.Full = test.input.Full
		if got := a.batteryStatus(); got != test.want {
			t.Errorf("battery status: %q, want %q", got, test.want)
		}
	}
}

func TestLowBatteryWarning(t *testing.T) {
	a, _ := testApp()
	a.status.Battery = 21
	if a.shouldWarnLowBattery() {
		t.Fatal("warned above threshold")
	}
	a.status.Battery = 20
	if !a.shouldWarnLowBattery() {
		t.Fatal("missing low battery warning")
	}
	for _, percent := range []int{20, 15, 5} {
		a.status.Battery = percent
		if a.shouldWarnLowBattery() {
			t.Fatal("repeated low battery warning")
		}
	}
	a.status.Connected = false
	a.shouldWarnLowBattery()
	a.status.Connected = true
	if a.shouldWarnLowBattery() {
		t.Fatal("reconnecting repeated the warning")
	}
	a.status.Selected = "b"
	if !a.shouldWarnLowBattery() {
		t.Fatal("second device did not get its own warning")
	}
	a.status.Selected = "a"
	a.status.Battery = 50
	a.shouldWarnLowBattery()
	a.status.Battery = 15
	if !a.shouldWarnLowBattery() {
		t.Fatal("battery recovery did not rearm the warning")
	}
}

func TestLowBatteryWarningRequiresKnownDevice(t *testing.T) {
	for _, mode := range []string{"disconnected", "unknown", "unselected"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := testApp()
			a.status.Battery = 15
			switch mode {
			case "disconnected":
				a.status.Connected = false
			case "unknown":
				a.status.BatteryKnown = false
			case "unselected":
				a.status.Selected = ""
			}
			if a.shouldWarnLowBattery() {
				t.Fatal("unexpected warning")
			}
		})
	}
}

func TestLowBatteryWhileCharging(t *testing.T) {
	a, _ := testApp()
	a.status.Battery = 20
	a.status.Charging = true
	if !a.shouldWarnLowBattery() {
		t.Fatal("missing warning at the threshold while charging")
	}
}
