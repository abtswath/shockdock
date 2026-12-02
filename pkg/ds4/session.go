//go:build windows

package ds4

import (
	"context"
	"sync"
)

type session interface {
	Read(context.Context) ([]byte, error)
	Write(context.Context, []byte) error
	Close() error
}

type backend interface {
	Enumerate() ([]DeviceInfo, error)
	Open(DeviceInfo) (session, error)
}

var enumeration = struct {
	sync.Mutex
	backend backend
}{backend: newBackend()}

func Enumerate() ([]DeviceInfo, error) {
	devices, err := Discover()
	if len(devices) != 0 {
		return devices, nil
	}
	return devices, err
}

// Discover returns available devices together with any error probing other
// devices, so callers can retry an incomplete discovery.
func Discover() ([]DeviceInfo, error) {
	enumeration.Lock()
	defer enumeration.Unlock()
	return enumeration.backend.Enumerate()
}
