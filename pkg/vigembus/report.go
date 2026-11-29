// Package vigembus communicates with the Windows ViGEmBus driver.
package vigembus

import "errors"

var (
	// ErrDriverMissing reports that Windows has no ViGEmBus driver installed.
	ErrDriverMissing = errors.New("未安装 ViGEmBus 驱动")
	// ErrInputNotReady reports that the virtual Xbox device has no pending USB read.
	// The input report was not delivered and may be retried.
	ErrInputNotReady = errors.New("ViGEmBus 暂无待读取的 Xbox 360 请求")
	// ErrUnsupported reports that the current platform cannot use ViGEmBus.
	ErrUnsupported = errors.New("ViGEmBus 仅支持 Windows")
)

type Button uint16

const (
	DPadUp Button = 1 << iota
	DPadDown
	DPadLeft
	DPadRight
	Start
	Back
	LeftThumb
	RightThumb
	LeftShoulder
	RightShoulder
	Guide
	_
	A
	B
	X
	Y
)

// Report describes the Xbox 360 input state sent to the driver.
type Report struct {
	Buttons                   Button
	LeftTrigger, RightTrigger byte
	LeftX, LeftY              int16
	RightX, RightY            int16
}

// Rumble contains the two motor intensities requested by the game.
type Rumble struct {
	Large, Small byte
}
