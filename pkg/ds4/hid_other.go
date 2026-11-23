//go:build !windows

package ds4

import "errors"

type unsupportedBackend struct{}

func newBackend() backend {
	return unsupportedBackend{}
}

func (unsupportedBackend) Enumerate() ([]DeviceInfo, error) {
	return nil, errors.New("当前仅支持 Windows 手柄接入")
}

func (unsupportedBackend) Open(DeviceInfo) (session, error) {
	return nil, errors.New("当前仅支持 Windows 手柄接入")
}

func disconnectDevice(DeviceInfo) error {
	return errors.New("当前仅支持 Windows 蓝牙断开")
}
