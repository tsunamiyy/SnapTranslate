//go:build windows

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows/registry"

	"snap-translate/internal/autostart"
)

const (
	appName      = "SnapTranslate"
	appVersion   = "1.1.1"
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\SnapTranslate`
)

//go:embed payload.exe.gz
var embeddedPayloadGZ []byte

//go:embed rapidocr.tar.gz
var embeddedRapidOCRTarGZ []byte

type SetupInfo struct {
	Mode          string `json:"mode"` // "install" or "uninstall"
	Version       string `json:"version"`
	DefaultDir    string `json:"defaultDir"`
	AlreadyExists bool   `json:"alreadyExists"`
}

type InstallOptions struct {
	InstallDir      string `json:"installDir"`
	DesktopShortcut bool   `json:"desktopShortcut"`
	StartMenu       bool   `json:"startMenu"`
	AutoStart       bool   `json:"autoStart"`
	LaunchAfter     bool   `json:"launchAfter"`
}

type SetupResult struct {
	OK      bool   `json:"ok"`
	Dir     string `json:"dir"`
	Message string `json:"message"`
}

type SetupService struct {
	isUninstall bool
}

func NewSetupService(isUninstall bool) *SetupService {
	return &SetupService{isUninstall: isUninstall}
}

func defaultInstallDir() string {
	if existing := readInstalledLocation(); existing != "" {
		return existing
	}
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		home, _ := os.UserHomeDir()
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(localAppData, appName)
}

func readInstalledLocation() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	val, _, err := k.GetStringValue("InstallLocation")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(val)
}

// GetInitInfo returns initial installer/uninstaller metadata to the UI.
func (s *SetupService) GetInitInfo() SetupInfo {
	dir := defaultInstallDir()
	mode := "install"
	if s.isUninstall {
		mode = "uninstall"
	}
	_, err := os.Stat(filepath.Join(dir, "SnapTranslate.exe"))
	return SetupInfo{
		Mode:          mode,
		Version:       appVersion,
		DefaultDir:    dir,
		AlreadyExists: err == nil,
	}
}

// PickInstallDir opens the native Windows folder browser for selecting the install directory.
func (s *SetupService) PickInstallDir(ctx context.Context, currentDir string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "选择 SnapTranslate 安装目录",
		DefaultPath: currentDir,
		Directory:   true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	chosen := paths[0]
	if !strings.EqualFold(filepath.Base(chosen), appName) {
		chosen = filepath.Join(chosen, appName)
	}
	return chosen, nil
}

// RunInstall extracts SnapTranslate.exe, creates shortcuts, registers Windows Uninstall entry,
// configures optional auto-start, and optionally launches the app.
func (s *SetupService) RunInstall(opts InstallOptions) (SetupResult, error) {
	dir := strings.TrimSpace(opts.InstallDir)
	if dir == "" {
		dir = defaultInstallDir()
	}
	if len(embeddedPayloadGZ) < 1024 {
		return SetupResult{}, errors.New("安装包内嵌程序数据无效，请重新构建安装程序")
	}

	// 1. Stop any running instance cleanly so we can overwrite SnapTranslate.exe safely.
	stopRunningApp()
	time.Sleep(350 * time.Millisecond)

	// 2. Create install directory.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return SetupResult{}, fmt.Errorf("创建安装目录失败: %w", err)
	}

	// 3. 解压内嵌主程序 SnapTranslate.exe 到目标目录
	targetExe := filepath.Join(dir, "SnapTranslate.exe")
	exeSizeKB, err := extractPayload(targetExe)
	if err != nil {
		return SetupResult{}, fmt.Errorf("写入主程序失败: %w", err)
	}

	// 3.5 若安装包内嵌了离线 OCR 引擎（PP-OCRv6 或 RapidOCR），一并解压到 engines\ 对应子目录
	if len(embeddedRapidOCRTarGZ) > 64 {
		engineDir := filepath.Join(dir, "engines")
		_ = os.RemoveAll(engineDir)
		engineKB, err := extractTarGz(embeddedRapidOCRTarGZ, engineDir)
		if err != nil {
			return SetupResult{}, fmt.Errorf("解压内置离线 OCR 引擎失败: %w", err)
		}
		exeSizeKB += engineKB
	}

	// 4. Copy this installer binary as Uninstall.exe inside the install directory.
	uninstallerPath := filepath.Join(dir, "Uninstall.exe")
	if selfPath, err := os.Executable(); err == nil && !strings.EqualFold(selfPath, uninstallerPath) {
		if rawSelf, err := os.ReadFile(selfPath); err == nil {
			_ = os.WriteFile(uninstallerPath, rawSelf, 0o755)
		}
	}

	// 5. Create Desktop & Start Menu shortcuts.
	if opts.DesktopShortcut {
		if desktop := desktopDir(); desktop != "" {
			_ = createShortcut(filepath.Join(desktop, "SnapTranslate.lnk"), targetExe, dir, "SnapTranslate 截图翻译")
		}
	}
	if opts.StartMenu {
		if smDir := startMenuAppDir(); smDir != "" {
			_ = os.MkdirAll(smDir, 0o755)
			_ = createShortcut(filepath.Join(smDir, "SnapTranslate.lnk"), targetExe, dir, "SnapTranslate 截图翻译")
			_ = createShortcut(filepath.Join(smDir, "卸载 SnapTranslate.lnk"), uninstallerPath, dir, "卸载 SnapTranslate")
		}
	}

	// 6. Register official Windows Apps & Features Uninstall entry (HKCU, no UAC needed).
	if err := registerUninstallEntry(dir, targetExe, uninstallerPath, exeSizeKB); err != nil {
		return SetupResult{}, fmt.Errorf("注册系统卸载项失败: %w", err)
	}

	// 7. Configure silent tray auto-start if checked.
	_ = autostart.SetForPath(targetExe, opts.AutoStart)

	// 8. Optionally launch SnapTranslate right away.
	if opts.LaunchAfter {
		cmd := exec.Command(targetExe)
		cmd.Dir = dir
		_ = cmd.Start()
	}

	return SetupResult{
		OK:      true,
		Dir:     dir,
		Message: "安装完成",
	}, nil
}

// RunUninstall stops SnapTranslate, removes shortcuts, auto-start, registry uninstall info,
// and schedules clean removal of the install directory.
func (s *SetupService) RunUninstall(installDir string) (SetupResult, error) {
	dir := strings.TrimSpace(installDir)
	if dir == "" {
		dir = defaultInstallDir()
	}

	stopRunningApp()
	time.Sleep(350 * time.Millisecond)

	// Remove auto-start entry.
	_ = autostart.SetForPath("", false)

	// Remove Desktop & Start Menu shortcuts.
	if desktop := desktopDir(); desktop != "" {
		_ = os.Remove(filepath.Join(desktop, "SnapTranslate.lnk"))
	}
	if smDir := startMenuAppDir(); smDir != "" {
		_ = os.RemoveAll(smDir)
	}

	// Remove Windows Apps & Features Uninstall registry key.
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallKey)

	// Remove main executable and bundled OCR engines immediately.
	_ = os.Remove(filepath.Join(dir, "SnapTranslate.exe"))
	_ = os.RemoveAll(filepath.Join(dir, "engines"))

	// Schedule clean delayed removal of Uninstall.exe & directory after this process exits.
	scheduleSelfCleanup(dir)

	return SetupResult{
		OK:      true,
		Dir:     dir,
		Message: "卸载完成",
	}, nil
}

// CloseApp exits the setup wizard cleanly.
func (s *SetupService) CloseApp() {
	mygo.App.Quit()
}

func extractPayload(destPath string) (uint32, error) {
	gr, err := gzip.NewReader(bytes.NewReader(embeddedPayloadGZ))
	if err != nil {
		return 0, err
	}
	defer gr.Close()

	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(f, gr)
	closeErr := f.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	return uint32(max(1, n/1024)), nil
}

func extractTarGz(raw []byte, destDir string) (uint32, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, err
	}
	gr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	cleanDest := filepath.Clean(destDir)
	var totalBytes int64

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		rel := filepath.Clean(hdr.Name)
		if rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			continue
		}
		target := filepath.Join(cleanDest, rel)
		if !strings.HasPrefix(filepath.Clean(target), cleanDest+string(os.PathSeparator)) {
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return 0, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return 0, err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				return 0, err
			}
			n, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return 0, copyErr
			}
			if closeErr != nil {
				return 0, closeErr
			}
			totalBytes += n
		}
	}
	return uint32(max(1, totalBytes/1024)), nil
}

func stopRunningApp() {
	for _, img := range []string{"SnapTranslate.exe", "RapidOCR-json.exe"} {
		cmd := exec.Command("taskkill.exe", "/F", "/IM", img)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		_ = cmd.Run()
	}
}

func desktopDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Desktop")
}

func startMenuAppDir() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return ""
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", appName)
}

func createShortcut(lnkPath, targetExe, workDir, description string) error {
	esc := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
	args := ""
	if strings.HasSuffix(strings.ToLower(targetExe), "uninstall.exe") {
		args = "--uninstall"
	}
	script := fmt.Sprintf(
		`$ws = New-Object -ComObject WScript.Shell; $s = $ws.CreateShortcut('%s'); $s.TargetPath = '%s'; $s.Arguments = '%s'; $s.WorkingDirectory = '%s'; $s.IconLocation = '%s,0'; $s.Description = '%s'; $s.Save()`,
		esc(lnkPath), esc(targetExe), esc(args), esc(workDir), esc(targetExe), esc(description),
	)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd.Run()
}

func registerUninstallEntry(dir, targetExe, uninstallerPath string, sizeKB uint32) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	_ = k.SetStringValue("DisplayName", appName)
	_ = k.SetStringValue("DisplayVersion", appVersion)
	_ = k.SetStringValue("Publisher", appName)
	_ = k.SetStringValue("DisplayIcon", targetExe+",0")
	_ = k.SetStringValue("InstallLocation", dir)
	_ = k.SetStringValue("UninstallString", fmt.Sprintf(`"%s" --uninstall`, uninstallerPath))
	_ = k.SetStringValue("QuietUninstallString", fmt.Sprintf(`"%s" --uninstall`, uninstallerPath))
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	_ = k.SetDWordValue("EstimatedSize", sizeKB)
	return nil
}

func scheduleSelfCleanup(dir string) {
	if dir == "" || len(dir) < 6 {
		return
	}
	cmdLine := fmt.Sprintf(`ping 127.0.0.1 -n 3 >nul & rmdir /s /q "%s"`, dir)
	cmd := exec.Command("cmd.exe", "/C", cmdLine)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	_ = cmd.Start()
}
