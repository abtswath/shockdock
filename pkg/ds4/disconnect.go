//go:build windows

package ds4

import "errors"

func Disconnect(info DeviceInfo) error {
	if info.Connection != Bluetooth {
		return errors.New("仅支持主动断开蓝牙手柄")
	}
	return disconnectDevice(info)
}
