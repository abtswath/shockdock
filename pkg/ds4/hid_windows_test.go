package ds4

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsHIDStructLayout(t *testing.T) {
	if size := unsafe.Sizeof(hidDeviceCaps{}); size != 64 {
		t.Errorf("HIDP_CAPS size: %d", size)
	}
	if size := unsafe.Sizeof(hidDeviceAttributes{}); size != 12 {
		t.Errorf("HIDD_ATTRIBUTES size: %d", size)
	}
}

func TestDisconnectRejectsUnknownBluetoothAddress(t *testing.T) {
	for _, serial := range []string{"", "000000000000", "not-an-address"} {
		if err := Disconnect(DeviceInfo{Connection: Bluetooth, Serial: serial}); err == nil {
			t.Fatalf("disconnect accepted an invalid address %q", serial)
		}
	}
}

func pipeDevice(t *testing.T) (*windowsDevice, windows.Handle) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(fmt.Sprintf(`\\.\pipe\shockdock-test-%d-%d`, os.Getpid(), time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	server, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED, windows.PIPE_TYPE_BYTE|windows.PIPE_WAIT, 1, 1024, 1024, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := newWindowsDevice(server, hidDeviceCaps{InputLength: 64})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	client, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(client) })
	return d, client
}

func TestWindowsPendingReadCancellation(t *testing.T) {
	d, client := pipeDevice(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := d.Read(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel pending read: %v", err)
	}

	want := []byte{1, 2, 3, 4}
	var count uint32
	if err := windows.WriteFile(client, want, &count, nil); err != nil {
		t.Fatal(err)
	}
	readCtx, readCancel := context.WithTimeout(context.Background(), time.Second)
	defer readCancel()
	actual, err := d.Read(readCtx)
	if err != nil || !slices.Equal(actual, want) {
		t.Fatalf("read after cancellation: %x, %v", actual, err)
	}
}

func TestWindowsReusesInputAndClearsOutputPadding(t *testing.T) {
	d, client := pipeDevice(t)
	d.caps.OutputLength = 8
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	var first *byte
	for _, report := range [][]byte{{1, 2, 3}, {4, 5}} {
		var count uint32
		if err := windows.WriteFile(client, report, &count, nil); err != nil {
			t.Fatal(err)
		}
		got, err := d.Read(ctx)
		if err != nil || !slices.Equal(got, report) {
			t.Fatalf("read: %v, %v", got, err)
		}
		if first != nil && first != &got[0] {
			t.Fatal("read allocated a new report buffer")
		}
		first = &got[0]
	}

	for _, report := range [][]byte{{3, 2, 1, 4}, {5}} {
		if err := d.Write(ctx, report); err != nil {
			t.Fatal(err)
		}
		var output [8]byte
		var count uint32
		if err := windows.ReadFile(client, output[:], &count, nil); err != nil {
			t.Fatal(err)
		}
		var want [8]byte
		copy(want[:], report)
		if output != want || count != uint32(len(want)) {
			t.Fatalf("padded output = %v (%d), want %v", output, count, want)
		}
	}
}

func TestWindowsCloseCancelsPendingRead(t *testing.T) {
	d, _ := pipeDevice(t)
	finished := make(chan error, 1)
	go func() {
		_, err := d.Read(context.Background())
		finished <- err
	}()
	select {
	case err := <-finished:
		t.Fatalf("pending read returned before close: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := waitFor(t, finished); err == nil {
		t.Fatal("pending read succeeded after close")
	}
	if _, err := d.Read(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("read after close: %v", err)
	}
}

func TestNormalizeSerial(t *testing.T) {
	cases := map[string]string{
		"AA:BB:CC:11:22:33": "aabbcc112233",
		"aa-bb-cc-11-22-33": "aabbcc112233",
		"aabbcc112233":      "aabbcc112233",
		"000000000000":      "",
		"not-a-ds4":         "",
		"zzbbcc112233":      "",
	}
	for input, want := range cases {
		if actual := normalizeSerial(input); actual != want {
			t.Errorf("normalizeSerial(%q): %q, want %q", input, actual, want)
		}
	}
}

func TestWindowsUSBAndBluetoothPaths(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{`\\?\hid#vid_054c&pid_05c4#device`, true},
		{`\\?\hid#vid_054c&pid_09cc&col01#device`, true},
		{`\\?\HID#{00001124-0000-1000-8000-00805F9B34FB}_VID&0002054C_PID&09CC#device`, true},
		{`\\?\hid#{00001124-0000-1000-8000-00805f9b34fb}_vid&0002054c_pid&05c4#device`, true},
		{`\\?\hid#vid_045e&pid_09cc#device`, false},
		{`\\?\hid#vid_054c&pid_0268#device`, false},
	}
	for _, test := range cases {
		if got := isDS4Path(test.path); got != test.want {
			t.Errorf("isDS4Path(%q) = %v, want %v", test.path, got, test.want)
		}
	}
}

func TestConnectionFromDeviceID(t *testing.T) {
	cases := []struct {
		id   string
		want Connection
	}{
		{`USB\VID_054C&PID_09CC\device`, USB},
		{`usb\vid_054c&pid_05c4&mi_03\device`, USB},
		{`BTHENUM\{00001124-0000-1000-8000-00805F9B34FB}_VID&0002054C_PID&09CC\device`, Bluetooth},
		{`bthledevice\device`, Bluetooth},
	}
	for _, test := range cases {
		got, err := connectionFromDeviceID(test.id)
		if err != nil || got != test.want {
			t.Errorf("connectionFromDeviceID(%q) = %q, %v; want %q", test.id, got, err, test.want)
		}
	}
	if _, err := connectionFromDeviceID(`ROOT\UNKNOWN\device`); err == nil {
		t.Fatal("unknown transport was silently treated as USB")
	}
}

func TestWindowsPaddedBluetoothInput(t *testing.T) {
	d, client := pipeDevice(t)
	d.caps.InputLength = 547
	report := make([]byte, 547)
	copy(report, bluetoothInput(usbInput()))
	var count uint32
	if err := windows.WriteFile(client, report, &count, nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	actual, err := d.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(actual) != 547 {
		t.Fatalf("report length: %d", len(actual))
	}
	state, err := ParseInput(Bluetooth, actual)
	if err != nil || !state.Valid {
		t.Fatalf("padded Bluetooth input: %+v, %v", state, err)
	}
}
