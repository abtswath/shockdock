package vigembus

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"time"

	"shockdock/internal/winio"

	"golang.org/x/sys/windows"
)

// Protocol: https://github.com/nefarius/ViGEmClient/blob/master/include/ViGEm/km/BusShared.h
var busGUID = windows.GUID{
	Data1: 0x96e42b22,
	Data2: 0xf5e9,
	Data3: 0x42f8,
	Data4: [8]byte{0xb0, 0x43, 0xed, 0x0f, 0x93, 0x2f, 0x01, 0x4f},
}

const (
	busDevice    = 0x2a << 16
	writeAccess  = 2 << 14
	readAccess   = 1 << 14
	ioctlBase    = 0x801
	ioctlPlugin  = busDevice | writeAccess | ioctlBase<<2
	ioctlUnplug  = busDevice | writeAccess | (ioctlBase+1)<<2
	ioctlVersion = busDevice | writeAccess | (ioctlBase+2)<<2
	ioctlReady   = busDevice | writeAccess | (ioctlBase+3)<<2
	ioctlRumble  = busDevice | writeAccess | readAccess | (ioctlBase+0x200)<<2
	ioctlSubmit  = busDevice | writeAccess | (ioctlBase+0x201)<<2

	commonVersion  = 1
	xbox360Wired   = 0
	xbox360Vendor  = 0x045e
	xbox360Product = 0x028e
)

// Xbox360 owns one virtual controller and its bus connection. Submit and
// WaitRumble may run concurrently. Use one WaitRumble caller at a time.
type Xbox360 struct {
	handle      windows.Handle
	serial      uint32
	closeSignal windows.Handle
	submit      *winio.Operation
	rumble      *winio.Operation
	submitMu    sync.Mutex
	rumbleMu    sync.Mutex

	mu        sync.Mutex
	ops       sync.WaitGroup
	closing   bool
	closeOnce sync.Once
	closeErr  error
}

// OpenXbox360 checks the bus protocol, creates a virtual controller and probes
// its input IOCTL. The context limits opening only.
func OpenXbox360(ctx context.Context) (*Xbox360, error) {
	paths, err := windows.CM_Get_Device_Interface_List("", &busGUID, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if err != nil && !errors.Is(err, windows.ERROR_NO_SUCH_DEVICE_INTERFACE) {
		return nil, fmt.Errorf("查找 ViGEmBus 设备：%w", err)
	}
	if len(paths) == 0 {
		installed, err := driverInstalled()
		if err != nil {
			return nil, fmt.Errorf("检查 ViGEmBus 服务：%w", err)
		}
		if !installed {
			return nil, ErrDriverMissing
		}
		return nil, errors.New("ViGEmBus 已安装，但设备接口不可用")
	}

	var openErr error
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := windows.StringToUTF16Ptr(path)
		handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
			windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			var target *Xbox360
			target, err = openTarget(ctx, handle)
			if err == nil {
				return target, nil
			}
		}
		openErr = errors.Join(openErr, err)
	}
	return nil, fmt.Errorf("连接 ViGEmBus：%w", openErr)
}

func driverInstalled() (bool, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, err
	}
	defer windows.CloseServiceHandle(manager)
	service, err := windows.OpenService(manager, windows.StringToUTF16Ptr("ViGEmBus"), windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	windows.CloseServiceHandle(service)
	return true, nil
}

func openTarget(ctx context.Context, handle windows.Handle) (*Xbox360, error) {
	version := request(commonVersion)
	if _, err := deviceControl(ctx, handle, ioctlVersion, version[:], nil); err != nil {
		windows.CloseHandle(handle)
		return nil, fmt.Errorf("检查 ViGEmBus 协议版本：%w", err)
	}

	var attachErr error
	for serial := uint32(1); serial <= math.MaxUint16; serial++ {
		var plugin [16]byte
		binary.LittleEndian.PutUint32(plugin[:4], uint32(len(plugin)))
		binary.LittleEndian.PutUint32(plugin[4:8], serial)
		binary.LittleEndian.PutUint32(plugin[8:12], xbox360Wired)
		binary.LittleEndian.PutUint16(plugin[12:14], xbox360Vendor)
		binary.LittleEndian.PutUint16(plugin[14:16], xbox360Product)
		_, attachErr = deviceControl(ctx, handle, ioctlPlugin, plugin[:], nil)
		if attachErr != nil {
			if errors.Is(attachErr, windows.ERROR_ALREADY_EXISTS) || errors.Is(attachErr, windows.ERROR_OBJECT_NAME_EXISTS) || errors.Is(attachErr, windows.ERROR_INVALID_PARAMETER) {
				continue
			}
			break
		}

		target := &Xbox360{handle: handle, serial: serial}
		if err := target.initIO(); err != nil {
			return nil, errors.Join(fmt.Errorf("初始化 ViGEmBus I/O：%w", err), target.Close())
		}
		ready := request(serial)
		_, err := deviceControl(ctx, handle, ioctlReady, ready[:], nil)
		// Drivers before 1.17 do not implement the separate readiness request.
		if err == nil || errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			err = target.Submit(ctx, Report{})
		}
		// XUSB signals readiness on an LED request. The first USB input read can arrive later.
		if err != nil && !errors.Is(err, ErrInputNotReady) {
			return nil, errors.Join(fmt.Errorf("启动虚拟 Xbox 360 手柄：%w", err), target.Close())
		}
		return target, nil
	}
	windows.CloseHandle(handle)
	return nil, fmt.Errorf("创建虚拟 Xbox 360 手柄：%w", attachErr)
}

func request(value uint32) [8]byte {
	var data [8]byte
	binary.LittleEndian.PutUint32(data[:4], uint32(len(data)))
	binary.LittleEndian.PutUint32(data[4:], value)
	return data
}

func (x *Xbox360) initIO() error {
	var err error
	x.closeSignal, err = windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	x.submit, err = winio.NewOperation(20)
	if err != nil {
		return err
	}
	data := x.submit.Buffer(20)
	binary.LittleEndian.PutUint32(data[:4], uint32(len(data)))
	binary.LittleEndian.PutUint32(data[4:8], x.serial)
	x.rumble, err = winio.NewOperation(12)
	return err
}

// Submit sends one complete XInput state. ErrInputNotReady means the driver
// has no pending USB read and has not updated its cached report.
func (x *Xbox360) Submit(ctx context.Context, report Report) error {
	x.submitMu.Lock()
	defer x.submitMu.Unlock()
	if !x.begin() {
		return context.Canceled
	}
	defer x.ops.Done()

	data := x.submit.Buffer(20)
	binary.LittleEndian.PutUint16(data[8:10], uint16(report.Buttons))
	data[10], data[11] = report.LeftTrigger, report.RightTrigger
	binary.LittleEndian.PutUint16(data[12:14], uint16(report.LeftX))
	binary.LittleEndian.PutUint16(data[14:16], uint16(report.LeftY))
	binary.LittleEndian.PutUint16(data[16:18], uint16(report.RightX))
	binary.LittleEndian.PutUint16(data[18:20], uint16(report.RightY))
	_, err := x.submit.Transfer(ctx, x.handle, x.closeSignal, func(count *uint32, overlap *windows.Overlapped) error {
		return windows.DeviceIoControl(x.handle, ioctlSubmit, &data[0], uint32(len(data)), nil, 0, count, overlap)
	})
	x.submit.StopWatching()
	if errors.Is(err, winio.ErrClosing) {
		return context.Canceled
	}
	if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
		// The XUSB driver returns the status of WdfIoQueueRetrieveNextRequest
		// before it copies the report into its cache.
		return ErrInputNotReady
	}
	return err
}

// WaitRumble waits for the game's next output report.
func (x *Xbox360) WaitRumble(ctx context.Context) (Rumble, error) {
	x.rumbleMu.Lock()
	defer x.rumbleMu.Unlock()
	if !x.begin() {
		return Rumble{}, context.Canceled
	}
	defer x.ops.Done()

	data := x.rumble.Buffer(12)
	binary.LittleEndian.PutUint32(data[:4], uint32(len(data)))
	binary.LittleEndian.PutUint32(data[4:8], x.serial)
	clear(data[8:])
	n, err := x.rumble.Transfer(ctx, x.handle, x.closeSignal, func(count *uint32, overlap *windows.Overlapped) error {
		return windows.DeviceIoControl(x.handle, ioctlRumble, &data[0], uint32(len(data)), &data[0], uint32(len(data)), count, overlap)
	})
	if errors.Is(err, winio.ErrClosing) {
		return Rumble{}, context.Canceled
	}
	if err != nil {
		return Rumble{}, err
	}
	if n != uint32(len(data)) || binary.LittleEndian.Uint32(data[4:8]) != x.serial {
		return Rumble{}, errors.New("ViGEmBus 返回了无效的振动报告")
	}
	return Rumble{Large: data[8], Small: data[9]}, nil
}

func (x *Xbox360) begin() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.closing {
		return false
	}
	x.ops.Add(1)
	return true
}

// Close cancels pending requests and removes the virtual controller.
func (x *Xbox360) Close() error {
	x.closeOnce.Do(func() {
		x.mu.Lock()
		x.closing = true
		x.mu.Unlock()
		if x.closeSignal != 0 {
			x.closeErr = windows.SetEvent(x.closeSignal)
		}
		x.ops.Wait()
		if x.submit != nil {
			x.closeErr = errors.Join(x.closeErr, x.submit.Close())
		}
		if x.rumble != nil {
			x.closeErr = errors.Join(x.closeErr, x.rumble.Close())
		}
		if x.closeSignal != 0 {
			x.closeErr = errors.Join(x.closeErr, windows.CloseHandle(x.closeSignal))
		}

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		data := request(x.serial)
		_, err := deviceControl(ctx, x.handle, ioctlUnplug, data[:], nil)
		x.closeErr = errors.Join(x.closeErr, err, windows.CloseHandle(x.handle))
	})
	return x.closeErr
}

func deviceControl(ctx context.Context, handle windows.Handle, code uint32, in, out []byte) (uint32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)

	overlap := &windows.Overlapped{HEvent: event}
	var n uint32
	var pinned runtime.Pinner
	pinned.Pin(overlap)
	pinned.Pin(&n)
	pinned.Pin(&in[0])
	defer pinned.Unpin()
	var output *byte
	if len(out) > 0 {
		output = &out[0]
		pinned.Pin(output)
	}

	err = windows.DeviceIoControl(handle, code, &in[0], uint32(len(in)), output, uint32(len(out)), &n, overlap)
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return n, err
	}

	canceled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		windows.CancelIoEx(handle, overlap)
		close(canceled)
	})
	err = windows.GetOverlappedResult(handle, overlap, &n, true)
	if !stop() {
		<-canceled
	}
	if err != nil && ctx.Err() != nil {
		return n, ctx.Err()
	}
	return n, err
}
