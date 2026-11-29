//go:build windows

package ds4

import "errors"

type Connection string

const (
	USB       Connection = "usb"
	Bluetooth Connection = "bluetooth"
)

type DeviceInfo struct {
	ID         string
	Path       string
	Name       string
	Serial     string
	Connection Connection
}

type Button uint32

const (
	Up Button = 1 << iota
	Right
	Down
	Left
	Square
	Cross
	Circle
	Triangle
	L1
	R1
	L2
	R2
	Share
	Options
	L3
	R3
	PS
	Touchpad
)

type Stick struct {
	X float64
	Y float64
}

const (
	TouchpadWidth  = 1920
	TouchpadHeight = 942
)

type TouchPoint struct {
	ID     byte
	Active bool
	X      uint16
	Y      uint16
}

type InputState struct {
	Valid          bool
	Buttons        Button
	LeftStick      Stick
	RightStick     Stick
	LeftTrigger    float64
	RightTrigger   float64
	Touches        [2]TouchPoint
	BatteryKnown   bool
	BatteryPercent int
	PowerConnected bool
	Charging       bool
	Full           bool
}

func (s InputState) Pressed(button Button) bool {
	return s.Buttons&button != 0
}

var ErrClosed = errors.New("ds4: gamepad is closed")
