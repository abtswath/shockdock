package app

import (
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

var (
	user32             = windows.NewLazySystemDLL("user32.dll")
	getWindowPlacement = user32.NewProc("GetWindowPlacement")
	setWindowPlacement = user32.NewProc("SetWindowPlacement")
)

type windowPlacement struct {
	length  uint32
	flags   uint32
	show    uint32
	minimum [2]int32
	maximum [2]int32
	normal  windows.Rect
}

func (p *windowPlacement) capture(window *mygo.Window, maximized bool) {
	value := windowPlacement{length: uint32(unsafe.Sizeof(*p))}
	ok, _, _ := getWindowPlacement.Call(window.NativeHandle(), uintptr(unsafe.Pointer(&value)))
	if ok == 0 {
		return
	}
	if value.show == windows.SW_SHOWMINIMIZED {
		value.show = windows.SW_SHOWNORMAL
		if maximized {
			value.show = windows.SW_SHOWMAXIMIZED
		}
	}
	*p = value
}

func (p windowPlacement) restore(window *mygo.Window) bool {
	if p.length == 0 {
		return false
	}
	maximized := p.show == windows.SW_SHOWMAXIMIZED
	p.flags = 0
	p.show = windows.SW_HIDE
	ok, _, _ := setWindowPlacement.Call(window.NativeHandle(), uintptr(unsafe.Pointer(&p)))
	if ok == 0 {
		return false
	}
	if maximized {
		window.Maximize()
	}
	window.Show()
	return true
}
