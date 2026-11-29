package vigembus

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	// This upgrade code identifies the official ViGEmBus Windows Installer package.
	busUpgradeCode     = "{67175F6C-AA18-43A7-AE60-2FC3FD10BF79}"
	busUninstallKey    = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\`
	ownerCommentPrefix = "ShockDock-"
)

var enumRelatedProducts = windows.NewLazySystemDLL("msi.dll").NewProc("MsiEnumRelatedProductsW")

type installOwner struct {
	Token string `json:"token"`
}

func ownerPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".shockdock", "vigembus-owner.json"), nil
}

func readInstallOwner(path string) (installOwner, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return installOwner{}, err
	}
	var owner installOwner
	if err := json.Unmarshal(data, &owner); err != nil {
		return installOwner{}, err
	}
	if len(owner.Token) < 26 || len(owner.Token) > 64 || strings.Trim(owner.Token, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return installOwner{}, errors.New("ViGEmBus 安装记录无效")
	}
	return owner, nil
}

func createInstallOwner(path string) (installOwner, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return installOwner{}, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return readInstallOwner(path)
	}
	if err != nil {
		return installOwner{}, err
	}

	owner := installOwner{Token: rand.Text()}
	writeErr := json.NewEncoder(file).Encode(owner)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		os.Remove(path)
		return installOwner{}, err
	}
	return owner, nil
}

func relatedProducts() ([]string, error) {
	// Windows Installer requires successive calls on the same OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	upgrade := windows.StringToUTF16Ptr(busUpgradeCode)
	var products []string
	for index := uintptr(0); ; index++ {
		var code [39]uint16
		result, _, _ := enumRelatedProducts.Call(uintptr(unsafe.Pointer(upgrade)), 0, index, uintptr(unsafe.Pointer(&code[0])))
		switch windows.Errno(result) {
		case windows.ERROR_NO_MORE_ITEMS:
			return products, nil
		case windows.ERROR_SUCCESS:
			products = append(products, windows.UTF16ToString(code[:]))
		default:
			return nil, windows.Errno(result)
		}
	}
}

func ownedProduct(owner installOwner) (string, error) {
	products, err := relatedProducts()
	if err != nil {
		return "", err
	}
	for _, product := range products {
		if _, err := windows.GUIDFromString(product); err != nil {
			return "", err
		}
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			key, err := registry.OpenKey(registry.LOCAL_MACHINE, busUninstallKey+product, registry.QUERY_VALUE|view)
			if errors.Is(err, registry.ErrNotExist) {
				continue
			}
			if err != nil {
				return "", err
			}
			comment, _, err := key.GetStringValue("Comments")
			key.Close()
			if err != nil && !errors.Is(err, registry.ErrNotExist) {
				return "", err
			}
			if comment == ownerCommentPrefix+owner.Token {
				return product, nil
			}
		}
	}
	return "", nil
}

// UninstallOwned removes the driver only if its Windows Installer registration
// contains the ownership token created by this user's ShockDock installation.
func UninstallOwned() (restart bool, err error) {
	path, err := ownerPath()
	if err != nil {
		return false, err
	}
	owner, err := readInstallOwner(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	product, err := ownedProduct(owner)
	if err != nil || product == "" {
		return false, err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return false, err
	}
	err = runElevated(0, filepath.Join(system, "msiexec.exe"), "/x "+product+" /passive /norestart")
	restart = restartRequired(err)
	if err != nil && !restart {
		return false, fmt.Errorf("卸载 ViGEmBus：%w", err)
	}
	os.Remove(path)
	return restart, nil
}

func restartRequired(err error) bool {
	return errors.Is(err, windows.ERROR_SUCCESS_REBOOT_REQUIRED) || errors.Is(err, windows.ERROR_SUCCESS_REBOOT_INITIATED)
}
