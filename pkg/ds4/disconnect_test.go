//go:build windows

package ds4

import "testing"

func TestDisconnectRejectsUSB(t *testing.T) {
	if err := Disconnect(DeviceInfo{Connection: USB}); err == nil {
		t.Fatal("USB disconnect was accepted")
	}
}
