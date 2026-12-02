package ds4

import (
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	registerDeviceNotification   = cfgDLL.NewProc("CM_Register_Notification")
	unregisterDeviceNotification = cfgDLL.NewProc("CM_Unregister_Notification")
	deviceChangeCallbacks        sync.Map
	deviceChangeID               atomic.Uintptr
	deviceChangeCallback         = windows.NewCallback(onDeviceChange)
)

type deviceInterfaceFilter struct {
	size, flags, kind, reserved uint32
	class                       windows.GUID
	padding                     [windows.MAX_DEVICE_ID_LEN*2 - 16]byte
}

type deviceInterfaceEvent struct {
	kind, reserved uint32
	class          windows.GUID
}

// WatchDeviceChanges signals when a DS4 HID interface arrives or is removed.
// Signals coalesce. Register before Enumerate to observe changes during discovery.
// Call stop when the watch is no longer needed.
func WatchDeviceChanges() (changes <-chan struct{}, stop func() error, err error) {
	if err := registerDeviceNotification.Find(); err != nil {
		return nil, nil, err
	}
	if err := unregisterDeviceNotification.Find(); err != nil {
		return nil, nil, err
	}

	events := make(chan struct{}, 1)
	id := deviceChangeID.Add(1)
	deviceChangeCallbacks.Store(id, events)
	filter := deviceInterfaceFilter{class: hidGUID}
	filter.size = uint32(unsafe.Sizeof(filter))
	var notification uintptr
	result, _, _ := registerDeviceNotification.Call(uintptr(unsafe.Pointer(&filter)), id,
		deviceChangeCallback, uintptr(unsafe.Pointer(&notification)))
	if result != 0 {
		deviceChangeCallbacks.Delete(id)
		return nil, nil, fmt.Errorf("监视 HID 设备失败：0x%08x", result)
	}

	stop = sync.OnceValue(func() error {
		result, _, _ := unregisterDeviceNotification.Call(notification)
		deviceChangeCallbacks.Delete(id)
		if result != 0 {
			return fmt.Errorf("停止监视 HID 设备失败：0x%08x", result)
		}
		return nil
	})
	return events, stop, nil
}

func onDeviceChange(_ uintptr, id, action uintptr, event unsafe.Pointer, size uintptr) uintptr {
	const (
		interfaceArrived = 0
		interfaceRemoved = 1
		linkOffset       = unsafe.Sizeof(deviceInterfaceEvent{})
	)
	if (action != interfaceArrived && action != interfaceRemoved) || event == nil || size < linkOffset+2 {
		return 0
	}
	link := unsafe.Slice((*uint16)(unsafe.Add(event, linkOffset)), (size-linkOffset)/2)
	if !isDS4Path(windows.UTF16ToString(link)) {
		return 0
	}
	if value, ok := deviceChangeCallbacks.Load(id); ok {
		select {
		case value.(chan struct{}) <- struct{}{}:
		default:
		}
	}
	return 0
}
