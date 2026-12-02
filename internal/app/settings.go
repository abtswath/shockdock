package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const defaultIdleDisconnectMinutes = 15

var idleDisconnectOptions = [...]int{5, 10, 15, 30}

type settings struct {
	AutoDisconnectMinutes int  `json:"autoDisconnectMinutes"`
	EmulateXbox360        bool `json:"emulateXbox360"`
	StartInTray           bool `json:"startInTray,omitempty"`
}

func loadSettings(path string) (settings, error) {
	defaults := settings{AutoDisconnectMinutes: defaultIdleDisconnectMinutes}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}

	result := defaults
	if err := json.Unmarshal(data, &result); err != nil {
		return defaults, err
	}
	if !slices.Contains(idleDisconnectOptions[:], result.AutoDisconnectMinutes) {
		return defaults, fmt.Errorf("自动断开时间无效：%d 分钟", result.AutoDisconnectMinutes)
	}
	return result, nil
}

func saveSettings(path string, value settings) error {
	if path == "" {
		return errors.New("无法找到用户目录")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	file, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	writeErr := encoder.Encode(value)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (a *App) updateSettings(next settings) bool {
	if err := saveSettings(a.settingsPath, next); err != nil {
		a.showError(fmt.Sprintf("保存配置失败：%v", err))
		return false
	}
	a.settings = next
	a.invalidate()
	return true
}

func (a *App) setIdleDisconnectMinutes(minutes int) {
	if minutes == a.settings.AutoDisconnectMinutes {
		return
	}
	next := a.settings
	next.AutoDisconnectMinutes = minutes
	if a.updateSettings(next) {
		a.controller.SetIdleDisconnectMinutes(minutes)
	}
}
