package ds4

import (
	"errors"
	"fmt"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	bluetoothDLL   = windows.NewLazySystemDLL("bthprops.cpl")
	firstRadio     = bluetoothDLL.NewProc("BluetoothFindFirstRadio")
	nextRadio      = bluetoothDLL.NewProc("BluetoothFindNextRadio")
	closeRadioFind = bluetoothDLL.NewProc("BluetoothFindRadioClose")
)

func disconnectDevice(info DeviceInfo) error {
	serial := normalizeSerial(info.Serial)
	if serial == "" {
		return errors.New("无法读取手柄蓝牙地址，不能主动断开")
	}
	address, err := strconv.ParseUint(serial, 16, 48)
	if err != nil {
		return fmt.Errorf("解析手柄蓝牙地址：%w", err)
	}

	params := uint32(4)
	var radio windows.Handle
	find, _, callErr := firstRadio.Call(uintptr(unsafe.Pointer(&params)), uintptr(unsafe.Pointer(&radio)))
	if find == 0 {
		return hidError("查找蓝牙适配器", callErr)
	}
	defer closeRadioFind.Call(find)

	var disconnectErr error
	for {
		var returned uint32
		disconnectErr = windows.DeviceIoControl(radio, 0x41000C, (*byte)(unsafe.Pointer(&address)), 8, nil, 0, &returned, nil)
		windows.CloseHandle(radio)
		if disconnectErr == nil {
			return nil
		}
		found, _, nextErr := nextRadio.Call(find, uintptr(unsafe.Pointer(&radio)))
		if found == 0 {
			if !errors.Is(nextErr, windows.ERROR_NO_MORE_ITEMS) {
				return errors.Join(disconnectErr, hidError("枚举蓝牙适配器", nextErr))
			}
			return fmt.Errorf("断开蓝牙手柄：%w", disconnectErr)
		}
	}
}
