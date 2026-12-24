//go:build windows

package autostart

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	valueName  = "SnapTranslate"
)

// IsEnabled reports whether SnapTranslate is registered in the current user's Windows Run key.
func IsEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()

	val, _, err := k.GetStringValue(valueName)
	return err == nil && strings.TrimSpace(val) != ""
}

// SetEnabled enables or disables silent tray auto-start at Windows login for the current user.
func SetEnabled(enabled bool) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取程序路径失败: %w", err)
	}
	return SetForPath(exePath, enabled)
}

// SetForPath registers or removes a specific executable path in the current user's Run key.
// Used by both the main app settings and the standalone Setup installer/uninstaller.
func SetForPath(exePath string, enabled bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开开机自启注册表失败: %w", err)
	}
	defer k.Close()

	if !enabled {
		err := k.DeleteValue(valueName)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}

	cmd := fmt.Sprintf(`"%s" --autostart`, exePath)
	return k.SetStringValue(valueName, cmd)
}
