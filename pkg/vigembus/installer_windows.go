package vigembus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const seeMaskNoCloseProcess = 0x40

var shellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

type shellExecuteInfo struct {
	Size       uint32
	Mask       uint32
	Owner      windows.HWND
	Verb       *uint16
	File       *uint16
	Parameters *uint16
	Directory  *uint16
	Show       int32
	Instance   windows.Handle
	IDList     uintptr
	Class      *uint16
	ClassKey   windows.Handle
	HotKey     uint32
	Icon       windows.Handle
	Process    windows.Handle
}

// InstallLatest downloads and verifies the official setup, then starts it
// with administrator consent. Once launched, setup is allowed to finish.
func InstallLatest(ctx context.Context, owner uintptr, progress func(DownloadProgress)) error {
	dir, err := os.MkdirTemp("", "shockdock-vigembus-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	path, err := downloadLatest(ctx, githubClient, dir, progress)
	if err != nil {
		return err
	}
	if err := verifyInstaller(path); err != nil {
		return fmt.Errorf("校验 ViGEmBus 安装包签名：%w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := runElevated(owner, path, "/norestart"); err != nil {
		if errors.Is(err, windows.ERROR_SUCCESS_REBOOT_REQUIRED) || errors.Is(err, windows.ERROR_SUCCESS_REBOOT_INITIATED) {
			return errors.New("ViGEmBus 已安装，重启 Windows 后再开启 Xbox 360 模拟")
		}
		return fmt.Errorf("安装 ViGEmBus：%w", err)
	}
	return nil
}

func verifyInstaller(path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	file := windows.WinTrustFileInfo{FilePath: name}
	file.Size = uint32(unsafe.Sizeof(file))
	trust := windows.WinTrustData{
		UIChoice:                        windows.WTD_UI_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		ProvFlags:                       windows.WTD_REVOCATION_CHECK_CHAIN_EXCLUDE_ROOT,
	}
	trust.Size = uint32(unsafe.Sizeof(trust))
	verifyErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &trust)
	trust.StateAction = windows.WTD_STATEACTION_CLOSE
	closeErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &trust)
	return errors.Join(verifyErr, closeErr)
}

func runElevated(owner uintptr, path, args string) error {
	executable, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	parameters, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	info := shellExecuteInfo{
		Mask:       seeMaskNoCloseProcess,
		Owner:      windows.HWND(owner),
		Verb:       windows.StringToUTF16Ptr("runas"),
		File:       executable,
		Parameters: parameters,
		Show:       windows.SW_SHOWNORMAL,
	}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, err := shellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return err
	}
	if info.Process == 0 {
		return errors.New("Windows 未返回安装进程")
	}
	defer windows.CloseHandle(info.Process)
	if _, err := windows.WaitForSingleObject(info.Process, windows.INFINITE); err != nil {
		return err
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(info.Process, &exitCode); err != nil {
		return err
	}
	if exitCode != 0 {
		return syscall.Errno(exitCode)
	}
	return nil
}
