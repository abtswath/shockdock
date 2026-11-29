//go:build !windows

package vigembus

import "context"

func InstallLatest(context.Context, uintptr, func(DownloadProgress)) error {
	return ErrUnsupported
}

func UninstallOwned() (bool, error) {
	return false, ErrUnsupported
}
