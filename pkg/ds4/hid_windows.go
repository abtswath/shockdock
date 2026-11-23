package ds4

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const hidWriteTimeout = 500 * time.Millisecond

var (
	hidDLL            = windows.NewLazySystemDLL("hid.dll")
	hidAttributes     = hidDLL.NewProc("HidD_GetAttributes")
	hidPreparsed      = hidDLL.NewProc("HidD_GetPreparsedData")
	hidFreeData       = hidDLL.NewProc("HidD_FreePreparsedData")
	hidCaps           = hidDLL.NewProc("HidP_GetCaps")
	hidSerial         = hidDLL.NewProc("HidD_GetSerialNumberString")
	hidFeature        = hidDLL.NewProc("HidD_GetFeature")
	hidGUID           = windows.GUID{Data1: 0x4D1E55B2, Data2: 0xF16F, Data3: 0x11CF, Data4: [8]byte{0x88, 0xCB, 0x00, 0x11, 0x11, 0x00, 0x00, 0x30}}
	errNotGamepad     = errors.New("不是受支持的 DS4 游戏控制器")
	cfgDLL            = windows.NewLazySystemDLL("cfgmgr32.dll")
	interfaceProperty = cfgDLL.NewProc("CM_Get_Device_Interface_PropertyW")
	locateDevNode     = cfgDLL.NewProc("CM_Locate_DevNodeW")
	parentDevNode     = cfgDLL.NewProc("CM_Get_Parent")
	devNodeID         = cfgDLL.NewProc("CM_Get_Device_IDW")
	deviceInstanceID  = windows.DEVPROPKEY{
		FmtID: windows.DEVPROPGUID{Data1: 0x78C34FC8, Data2: 0x104A, Data3: 0x4ACA, Data4: [8]byte{0x9E, 0xA4, 0x52, 0x4D, 0x52, 0x99, 0x6E, 0x57}},
		PID:   256,
	}
)

type hidDeviceCaps struct {
	Usage         uint16
	UsagePage     uint16
	InputLength   uint16
	OutputLength  uint16
	FeatureLength uint16
	Reserved      [17]uint16
	Counts        [10]uint16
}

type hidDeviceAttributes struct {
	Size    uint32
	Vendor  uint16
	Product uint16
	Version uint16
}

type windowsBackend struct {
	cache map[string]DeviceInfo
}

func newBackend() backend {
	return &windowsBackend{cache: make(map[string]DeviceInfo)}
}

func (b *windowsBackend) Enumerate() ([]DeviceInfo, error) {
	paths, err := windows.CM_Get_Device_Interface_List("", &hidGUID, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	if errors.Is(err, windows.ERROR_NO_SUCH_DEVICE_INTERFACE) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	next := make(map[string]DeviceInfo)
	var devices []DeviceInfo
	var probeErr error
	for _, path := range paths {
		if !isDS4Path(path) {
			continue
		}

		info, cached := b.cache[path]
		if !cached || info.Serial == "" {
			info, err = inspectDevice(path)
			if errors.Is(err, errNotGamepad) {
				continue
			}
			if err != nil {
				probeErr = err
				continue
			}
		}
		next[path] = info
		devices = append(devices, info)
	}
	b.cache = next
	if len(devices) == 0 && probeErr != nil {
		return nil, probeErr
	}
	return devices, nil
}

func isDS4Path(path string) bool {
	path = strings.ToLower(path)
	vendor := strings.Contains(path, "vid_054c") || strings.Contains(path, "vid&0002054c")
	product := strings.Contains(path, "pid_05c4") || strings.Contains(path, "pid_09cc") ||
		strings.Contains(path, "pid&05c4") || strings.Contains(path, "pid&09cc")
	return vendor && product
}

func inspectDevice(path string) (DeviceInfo, error) {
	handle, err := openHID(path, 0, 0)
	if err != nil {
		return DeviceInfo{}, err
	}
	defer windows.CloseHandle(handle)

	attributes := hidDeviceAttributes{Size: uint32(unsafe.Sizeof(hidDeviceAttributes{}))}
	result, _, callErr := hidAttributes.Call(uintptr(handle), uintptr(unsafe.Pointer(&attributes)))
	if result == 0 {
		return DeviceInfo{}, hidError("读取设备属性", callErr)
	}
	if attributes.Vendor != 0x054C || (attributes.Product != 0x05C4 && attributes.Product != 0x09CC) {
		return DeviceInfo{}, errNotGamepad
	}

	caps, err := getCaps(handle)
	if err != nil {
		return DeviceInfo{}, err
	}
	if caps.UsagePage != 1 || caps.Usage != 5 {
		return DeviceInfo{}, errNotGamepad
	}

	connection, err := getDeviceConnection(path)
	if err != nil {
		return DeviceInfo{}, err
	}
	info := DeviceInfo{Path: path, Name: "DualShock 4", Connection: connection}

	var serial [128]uint16
	result, _, _ = hidSerial.Call(uintptr(handle), uintptr(unsafe.Pointer(&serial[0])), uintptr(len(serial)*2))
	if result != 0 {
		info.Serial = normalizeSerial(windows.UTF16ToString(serial[:]))
	}
	if info.Connection == USB {
		if report, featureErr := getFeature(handle, 0x12, int(caps.FeatureLength)); featureErr == nil && len(report) >= 7 {
			serial := normalizeSerial(fmt.Sprintf("%02x%02x%02x%02x%02x%02x", report[6], report[5], report[4], report[3], report[2], report[1]))
			if serial != "" {
				info.Serial = serial
			}
		}
	}
	info.ID = info.Serial
	if info.ID == "" {
		info.ID = strings.ToLower(path)
	}
	return info, nil
}

func getDeviceConnection(path string) (Connection, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var instanceID [windows.MAX_DEVICE_ID_LEN]uint16
	var propertyType windows.DEVPROPTYPE
	length := uint32(len(instanceID) * 2)
	result, _, _ := interfaceProperty.Call(
		uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&deviceInstanceID)),
		uintptr(unsafe.Pointer(&propertyType)), uintptr(unsafe.Pointer(&instanceID[0])),
		uintptr(unsafe.Pointer(&length)), 0,
	)
	if result != uintptr(windows.CR_SUCCESS) {
		return "", fmt.Errorf("读取 HID 设备实例失败：0x%08x", result)
	}
	if propertyType != windows.DEVPROP_TYPE_STRING {
		return "", errors.New("HID 设备实例属性类型无效")
	}

	var node windows.DEVINST
	result, _, _ = locateDevNode.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(&instanceID[0])), 0)
	if result != uintptr(windows.CR_SUCCESS) {
		return "", fmt.Errorf("定位 HID 设备节点失败：0x%08x", result)
	}
	var parent windows.DEVINST
	result, _, _ = parentDevNode.Call(uintptr(unsafe.Pointer(&parent)), uintptr(node), 0)
	if result != uintptr(windows.CR_SUCCESS) {
		return "", fmt.Errorf("读取 HID 父设备失败：0x%08x", result)
	}
	var parentID [windows.MAX_DEVICE_ID_LEN]uint16
	result, _, _ = devNodeID.Call(uintptr(parent), uintptr(unsafe.Pointer(&parentID[0])), uintptr(len(parentID)), 0)
	if result != uintptr(windows.CR_SUCCESS) {
		return "", fmt.Errorf("读取 HID 父设备标识失败：0x%08x", result)
	}
	return connectionFromDeviceID(windows.UTF16ToString(parentID[:]))
}

func connectionFromDeviceID(id string) (Connection, error) {
	id = strings.ToUpper(id)
	switch {
	case strings.HasPrefix(id, `USB\`):
		return USB, nil
	case strings.HasPrefix(id, `BTHENUM\`), strings.HasPrefix(id, `BTHLEDEVICE\`):
		return Bluetooth, nil
	default:
		return "", fmt.Errorf("无法识别 HID 连接类型：%s", id)
	}
}

func normalizeSerial(serial string) string {
	serial = strings.ToLower(strings.NewReplacer(":", "", "-", "", " ", "").Replace(serial))
	if len(serial) != 12 || serial == "000000000000" {
		return ""
	}
	for _, char := range serial {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return ""
		}
	}
	return serial
}

func (b *windowsBackend) Open(info DeviceInfo) (session, error) {
	handle, err := openHID(info.Path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_FLAG_OVERLAPPED)
	if err != nil {
		return nil, err
	}
	caps, err := getCaps(handle)
	if err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}

	if info.Connection == Bluetooth {
		_, featureErr := getFeature(handle, 0x02, int(caps.FeatureLength))
		if featureErr != nil {
			connection := &windowsDevice{handle: handle, caps: caps, done: make(chan struct{})}
			ctx, cancel := context.WithTimeout(context.Background(), hidWriteTimeout)
			err = connection.Write(ctx, RumbleReport(Bluetooth, 0, 0))
			cancel()
			if err != nil {
				connection.Close()
				return nil, fmt.Errorf("启用蓝牙完整报告：%w", err)
			}
			return connection, nil
		}
	}
	return &windowsDevice{handle: handle, caps: caps, done: make(chan struct{})}, nil
}

func openHID(path string, access, flags uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, flags, 0)
}

func getCaps(handle windows.Handle) (hidDeviceCaps, error) {
	var data uintptr
	result, _, err := hidPreparsed.Call(uintptr(handle), uintptr(unsafe.Pointer(&data)))
	if result == 0 {
		return hidDeviceCaps{}, hidError("读取 HID 描述符", err)
	}
	defer hidFreeData.Call(data)

	var caps hidDeviceCaps
	result, _, _ = hidCaps.Call(data, uintptr(unsafe.Pointer(&caps)))
	if result != 0x00110000 {
		return hidDeviceCaps{}, fmt.Errorf("读取 HID 能力失败：0x%08x", result)
	}
	return caps, nil
}

func getFeature(handle windows.Handle, id byte, length int) ([]byte, error) {
	report := make([]byte, max(length, 64))
	report[0] = id
	result, _, err := hidFeature.Call(uintptr(handle), uintptr(unsafe.Pointer(&report[0])), uintptr(len(report)))
	if result == 0 {
		return nil, hidError("读取 HID 功能报告", err)
	}
	return report, nil
}

func hidError(operation string, err error) error {
	if err == nil || errors.Is(err, windows.ERROR_SUCCESS) {
		return fmt.Errorf("%s失败", operation)
	}
	return fmt.Errorf("%s：%w", operation, err)
}

type windowsDevice struct {
	handle windows.Handle
	caps   hidDeviceCaps
	mu     sync.Mutex
	closed bool
	done   chan struct{}
	wg     sync.WaitGroup
}

func (d *windowsDevice) Read(ctx context.Context) ([]byte, error) {
	report := make([]byte, int(d.caps.InputLength))
	n, err := d.transfer(ctx, report, false)
	return report[:n], err
}

func (d *windowsDevice) Write(ctx context.Context, report []byte) error {
	length := max(len(report), int(d.caps.OutputLength))
	buffer := make([]byte, length)
	copy(buffer, report)
	n, err := d.transfer(ctx, buffer, true)
	if err == nil && n != len(buffer) {
		return errors.New("HID 输出报告未完整写入")
	}
	return err
}

func (d *windowsDevice) transfer(ctx context.Context, data []byte, write bool) (int, error) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return 0, ErrClosed
	}
	d.wg.Add(1)
	d.mu.Unlock()
	defer d.wg.Done()

	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)
	overlap := &windows.Overlapped{HEvent: event}
	var count uint32
	var pinned runtime.Pinner
	pinned.Pin(overlap)
	pinned.Pin(&count)
	if len(data) > 0 {
		pinned.Pin(&data[0])
	}
	defer pinned.Unpin()

	if write {
		err = windows.WriteFile(d.handle, data, &count, overlap)
	} else {
		err = windows.ReadFile(d.handle, data, &count, overlap)
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return int(count), err
	}

	for {
		select {
		case <-ctx.Done():
			windows.CancelIoEx(d.handle, overlap)
			windows.GetOverlappedResult(d.handle, overlap, &count, true)
			return 0, ctx.Err()
		case <-d.done:
			windows.CancelIoEx(d.handle, overlap)
			windows.GetOverlappedResult(d.handle, overlap, &count, true)
			return 0, ErrClosed
		default:
		}

		status, waitErr := windows.WaitForSingleObject(event, 50)
		if waitErr != nil {
			windows.CancelIoEx(d.handle, overlap)
			windows.GetOverlappedResult(d.handle, overlap, &count, true)
			return 0, waitErr
		}
		if status == windows.WAIT_OBJECT_0 {
			err = windows.GetOverlappedResult(d.handle, overlap, &count, false)
			return int(count), err
		}
	}
}

func (d *windowsDevice) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	close(d.done)
	windows.CancelIoEx(d.handle, nil)
	d.wg.Wait()
	return windows.CloseHandle(d.handle)
}
