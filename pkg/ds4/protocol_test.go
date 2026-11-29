//go:build windows

package ds4

import (
	"encoding/binary"
	"math"
	"testing"
)

func usbInput() []byte {
	report := make([]byte, 64)
	report[0] = 1
	copy(report[1:5], []byte{128, 128, 128, 128})
	report[5] = 8
	return report
}

func bluetoothInput(usb []byte) []byte {
	report := make([]byte, 78)
	report[0] = 0x11
	report[1] = 0x80
	copy(report[3:], usb[1:])
	binary.LittleEndian.PutUint32(report[74:], reportCRC(0xA1, report[:74]))
	return report
}

func TestInputTransports(t *testing.T) {
	usb := usbInput()
	copy(usb[1:5], []byte{0, 255, 128, 64})
	usb[5] = 0xF1
	usb[6] = 0xFF
	usb[7] = 0xFF
	usb[8] = 128
	usb[9] = 255
	usb[30] = 0x16

	for _, connection := range []Connection{USB, Bluetooth} {
		t.Run(string(connection), func(t *testing.T) {
			report := usb
			if connection == Bluetooth {
				report = bluetoothInput(usb)
			}
			state, err := ParseInput(connection, report)
			if err != nil {
				t.Fatal(err)
			}
			wantButtons := Up | Right | Square | Cross | Circle | Triangle | L1 | R1 | L2 | R2 | Share | Options | L3 | R3 | PS | Touchpad
			if state.Buttons != wantButtons {
				t.Errorf("buttons: got %b, want %b", state.Buttons, wantButtons)
			}
			if state.LeftStick != (Stick{-1, 1}) || state.RightStick != (Stick{0, -0.5}) {
				t.Errorf("sticks: %+v / %+v", state.LeftStick, state.RightStick)
			}
			if math.Abs(state.LeftTrigger-128.0/255) > 0.00001 || state.RightTrigger != 1 {
				t.Errorf("triggers: %v / %v", state.LeftTrigger, state.RightTrigger)
			}
			if !state.Valid || !state.BatteryKnown || state.BatteryPercent != 65 || !state.PowerConnected || !state.Charging || state.Full {
				t.Errorf("battery/state: %+v", state)
			}
		})
	}
}

func TestTouchpadReports(t *testing.T) {
	for _, connection := range []Connection{USB, Bluetooth} {
		t.Run(string(connection), func(t *testing.T) {
			report := usbInput()
			offset := 1
			maxFrames := 3
			if connection == Bluetooth {
				report = bluetoothInput(report)
				offset = 3
				maxFrames = 4
			}
			report[offset+32] = byte(maxFrames)
			for frame := 0; frame < maxFrames; frame++ {
				start := offset + 34 + frame*9
				copy(report[start:start+8], []byte{7, byte(frame), 0, 0, 0x88, 0xFF, 0xD7, 0x3A})
			}
			start := offset + 34 + (maxFrames-1)*9
			copy(report[start:start+4], []byte{7, 0x7F, 0xD7, 0x3A})
			if connection == Bluetooth {
				binary.LittleEndian.PutUint32(report[74:], reportCRC(0xA1, report[:74]))
			}
			state, err := ParseInput(connection, report)
			if err != nil {
				t.Fatal(err)
			}
			want := [2]TouchPoint{
				{ID: 7, Active: true, X: 1919, Y: 941},
				{ID: 8, Active: false, X: 1919, Y: 941},
			}
			if state.Touches != want {
				t.Fatalf("touch points: %+v, want %+v", state.Touches, want)
			}
			report[offset+32] = byte(maxFrames + 1)
			if connection == Bluetooth {
				binary.LittleEndian.PutUint32(report[74:], reportCRC(0xA1, report[:74]))
			}
			if _, err := ParseInput(connection, report); err == nil {
				t.Fatal("accepted too many touch frames")
			}
		})
	}
}

func TestNoTouchFrameAndBasicBluetooth(t *testing.T) {
	for _, connection := range []Connection{USB, Bluetooth} {
		report := usbInput()
		if connection == Bluetooth {
			report = bluetoothInput(report)
		}
		state, err := ParseInput(connection, report)
		if err != nil || state.Touches != [2]TouchPoint{} {
			t.Fatalf("empty touch frames created contacts: %+v, %v", state.Touches, err)
		}
	}
	state, err := ParseInput(Bluetooth, usbInput()[:10])
	if err != nil || state.Touches != [2]TouchPoint{} {
		t.Fatalf("basic Bluetooth created contacts: %+v, %v", state.Touches, err)
	}
}

func TestDirectionsAndRelease(t *testing.T) {
	want := []Button{Up, Up | Right, Right, Right | Down, Down, Down | Left, Left, Left | Up, 0, 0}
	for hat, buttons := range want {
		report := usbInput()
		report[5] = byte(hat)
		state, err := ParseInput(USB, report)
		if err != nil || state.Buttons != buttons {
			t.Errorf("hat %d: buttons %b, err %v", hat, state.Buttons, err)
		}
	}
}

func TestBatteryStates(t *testing.T) {
	cases := []struct {
		value    byte
		known    bool
		percent  int
		charging bool
		full     bool
	}{
		{0x00, true, 5, false, false},
		{0x08, true, 85, false, false},
		{0x09, true, 95, false, false},
		{0x18, true, 85, true, false},
		{0x1A, true, 100, true, false},
		{0x1B, true, 100, false, true},
		{0x1F, false, 0, false, false},
	}
	for _, test := range cases {
		report := usbInput()
		report[30] = test.value
		state, err := ParseInput(USB, report)
		if err != nil || state.BatteryKnown != test.known || state.BatteryPercent != test.percent || state.PowerConnected != (test.value&0x10 != 0) || state.Charging != test.charging || state.Full != test.full {
			t.Errorf("battery 0x%x: %+v, %v", test.value, state, err)
		}
	}

	for _, report := range [][]byte{usbInput()[:10], usbInput()} {
		state, err := ParseInput(Bluetooth, report)
		if err != nil || state.BatteryKnown || !state.Valid {
			t.Errorf("basic Bluetooth must not invent battery data: %+v, %v", state, err)
		}
	}
}

func TestRejectInvalidReports(t *testing.T) {
	valid := bluetoothInput(usbInput())
	badCRC := append([]byte(nil), valid...)
	badCRC[6] ^= 1
	noHID := append([]byte(nil), valid...)
	noHID[1] = 0
	binary.LittleEndian.PutUint32(noHID[74:], reportCRC(0xA1, noHID[:74]))
	unknown := usbInput()
	unknown[0] = 0x99

	cases := [][]byte{nil, {1}, usbInput()[:9], usbInput()[:30], valid[:77], badCRC, noHID, unknown}
	for _, report := range cases {
		if _, err := ParseInput(Bluetooth, report); err == nil {
			t.Errorf("accepted invalid report: %x", report)
		}
	}
	if _, err := ParseInput(USB, valid); err == nil {
		t.Fatal("accepted Bluetooth framing on USB")
	}
}

func TestPaddedBluetoothReportValidation(t *testing.T) {
	report := make([]byte, 547)
	copy(report, bluetoothInput(usbInput()))
	want, err := ParseInput(Bluetooth, report[:78])
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseInput(Bluetooth, report)
	if err != nil || got != want {
		t.Fatalf("padded input: %+v, %v; want %+v", got, err, want)
	}
	report[6] ^= 1
	if _, err := ParseInput(Bluetooth, report); err == nil {
		t.Fatal("accepted a padded report with an invalid CRC")
	}
	report[6] ^= 1
	report[100] = 1
	if _, err := ParseInput(Bluetooth, report); err == nil {
		t.Fatal("accepted nonzero data after the Bluetooth report")
	}
}

func TestRumbleReports(t *testing.T) {
	usb := RumbleReport(USB, 0x45, 0x67)
	if len(usb) != 32 || usb[0] != 5 || usb[1] != 1 || usb[4] != 0x67 || usb[5] != 0x45 {
		t.Fatalf("USB output: %x", usb)
	}
	bt := RumbleReport(Bluetooth, 0x45, 0x67)
	if len(bt) != 78 || bt[0] != 0x11 || bt[1] != 0xC4 || bt[3] != 1 || bt[6] != 0x67 || bt[7] != 0x45 {
		t.Fatalf("Bluetooth output: %x", bt)
	}
	if got := binary.LittleEndian.Uint32(bt[74:]); got != 0x070CD409 {
		t.Errorf("Bluetooth output CRC: %08x", got)
	}
	for _, connection := range []Connection{USB, Bluetooth} {
		report := RumbleReport(connection, 0, 0)
		offset := 4
		if connection == Bluetooth {
			offset = 6
		}
		if report[offset] != 0 || report[offset+1] != 0 {
			t.Errorf("stop output did not clear both motors: %x", report)
		}
	}
}

func FuzzParseInput(f *testing.F) {
	f.Add(string(USB), usbInput())
	f.Add(string(Bluetooth), bluetoothInput(usbInput()))
	f.Fuzz(func(t *testing.T, connection string, report []byte) {
		state, err := ParseInput(Connection(connection), report)
		if err == nil && (state.LeftStick.X < -1 || state.LeftStick.X > 1 || state.RightStick.Y < -1 || state.RightStick.Y > 1) {
			t.Fatalf("axis outside range: %+v", state)
		}
	})
}

func TestLightbarReportsPreserveMotorFlags(t *testing.T) {
	usb := LightbarReport(USB, 10, 20, 30)
	if len(usb) != 32 || usb[0] != 5 || usb[1] != 2 || usb[4] != 0 || usb[5] != 0 || usb[6] != 10 || usb[7] != 20 || usb[8] != 30 {
		t.Fatalf("USB lightbar output: %x", usb)
	}
	bt := LightbarReport(Bluetooth, 10, 20, 30)
	if len(bt) != 78 || bt[0] != 0x11 || bt[3] != 2 || bt[6] != 0 || bt[7] != 0 || bt[8] != 10 || bt[9] != 20 || bt[10] != 30 {
		t.Fatalf("Bluetooth lightbar output: %x", bt)
	}
	if binary.LittleEndian.Uint32(bt[74:]) != reportCRC(0xA2, bt[:74]) {
		t.Fatal("lightbar update did not recalculate the Bluetooth CRC")
	}
}
