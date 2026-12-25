package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/egoist/mygo"

	"snap-translate/internal/autostart"
	"snap-translate/internal/capture"
	"snap-translate/internal/clipboard"
	"snap-translate/internal/config"
	"snap-translate/internal/ocr"
	"snap-translate/internal/translate"
)

// CaptureSession describes the frozen full-monitor frame sent to the overlay window.
type CaptureSession struct {
	SessionID    string               `json:"sessionId"`
	Mode         string               `json:"mode"` // "capture", "translate", or "pin"
	ImageDataURL string               `json:"imageDataUrl"`
	PhysWidth    int                  `json:"physWidth"`
	PhysHeight   int                  `json:"physHeight"`
	DisplayX     int                  `json:"displayX"`
	DisplayY     int                  `json:"displayY"`
	DisplayW     int                  `json:"displayW"`
	DisplayH     int                  `json:"displayH"`
	InitCursorX  int                  `json:"initCursorX"`
	InitCursorY  int                  `json:"initCursorY"`
	Scale        float64              `json:"scale"`
	Windows      []capture.WindowRect `json:"windows"`
}

// CursorPos represents the live cursor position relative to the active capture monitor (physical px).
type CursorPos struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// TranslateImageRequest is sent by the frontend to OCR and translate a cropped screenshot.
type TranslateImageRequest struct {
	ImageDataURL   string `json:"imageDataUrl"`
	SourceLang     string `json:"sourceLang"`
	TargetLang     string `json:"targetLang"`
	EngineOverride string `json:"engineOverride"` // "", "free", "llm"
	SaveToHistory  bool   `json:"saveToHistory"`
	FocusMain      bool   `json:"focusMain"`
}

// TranslateExtractedRequest accepts blocks already extracted by the bundled offline PP-OCRv4 engine.
type TranslateExtractedRequest struct {
	ImageDataURL   string          `json:"imageDataUrl"`
	ImageWidth     int             `json:"imageWidth"`
	ImageHeight    int             `json:"imageHeight"`
	OCRLanguage    string          `json:"ocrLanguage"`
	Blocks         []ocr.TextBlock `json:"blocks"`
	SourceLang     string          `json:"sourceLang"`
	TargetLang     string          `json:"targetLang"`
	EngineOverride string          `json:"engineOverride"`
	SaveToHistory  bool            `json:"saveToHistory"`
	FocusMain      bool            `json:"focusMain"`
}

// RetranslateRequest re-translates already extracted text or OCR blocks without re-running OCR.
type RetranslateRequest struct {
	RecordID       string          `json:"recordId"`
	Blocks         []ocr.TextBlock `json:"blocks"`
	SourceText     string          `json:"sourceText"`
	SourceLang     string          `json:"sourceLang"`
	TargetLang     string          `json:"targetLang"`
	EngineOverride string          `json:"engineOverride"`
}

// TranslationRecord is a complete screenshot OCR + translation entry.
type TranslationRecord struct {
	ID             string          `json:"id"`
	CreatedAt      string          `json:"createdAt"`
	ImageDataURL   string          `json:"imageDataUrl"`
	ImageWidth     int             `json:"imageWidth"`
	ImageHeight    int             `json:"imageHeight"`
	SourceLang     string          `json:"sourceLang"`
	DetectedLang   string          `json:"detectedLang"`
	TargetLang     string          `json:"targetLang"`
	Provider       string          `json:"provider"`
	OCRLanguage    string          `json:"ocrLanguage"`
	SourceText     string          `json:"sourceText"`
	TranslatedText string          `json:"translatedText"`
	Blocks         []ocr.TextBlock `json:"blocks"`
}

// PinRequest opens an always-on-top floating pin window on the desktop.
type PinRequest struct {
	ImageDataURL   string          `json:"imageDataUrl"`
	Width          int             `json:"width"`
	Height         int             `json:"height"`
	X              int             `json:"x"`
	Y              int             `json:"y"`
	Blocks         []ocr.TextBlock `json:"blocks"`
	SourceText     string          `json:"sourceText"`
	TranslatedText string          `json:"translatedText"`
	ViewMode       string          `json:"viewMode"` // "image", "inplace", "bilingual"
}

// PinState is the state stored for an active floating pin window.
type PinState struct {
	ID             string          `json:"id"`
	ImageDataURL   string          `json:"imageDataUrl"`
	Width          int             `json:"width"`
	Height         int             `json:"height"`
	Blocks         []ocr.TextBlock `json:"blocks"`
	SourceText     string          `json:"sourceText"`
	TranslatedText string          `json:"translatedText"`
	ViewMode       string          `json:"viewMode"`
	Opacity        float64         `json:"opacity"`
}

// HotkeyStatus reports whether global hotkeys registered cleanly.
type HotkeyStatus struct {
	Capture    string `json:"capture"`
	Translate  string `json:"translate"`
	CapturePin string `json:"capturePin"`
	Pin        string `json:"pin"`
	Warnings   string `json:"warnings"`
}

// AppNotification pushes brief toast notifications to the main UI.
type AppNotification struct {
	Level   string `json:"level"` // "info", "success", "error"
	Message string `json:"message"`
}

type pinEntry struct {
	state PinState
	win   *mygo.Window
}

// Service is bound to the MyGo frontend and orchestrates windows, OCR, translation, and pins.
type Service struct {
	cfgStore      *config.Store
	ocrEngine     *ocr.Engine
	ppocrv6Engine *ocr.PPOCRv6Engine
	rapidEngine   *ocr.RapidEngine
	translator    *translate.Service

	mu             sync.RWMutex
	mainWin        *mygo.Window
	overlayWin     *mygo.Window
	overlayVisible bool
	capturing      bool
	currentSession *CaptureSession
	captureOriginX int
	captureOriginY int
	history        []TranslationRecord
	pins           map[string]*pinEntry
	hotkeyStatus   HotkeyStatus
	seq            atomic.Uint64
	quitting       atomic.Bool

	emitOverlay       func(win *mygo.Window, session CaptureSession)
	emitRecord        func(win *mygo.Window, rec TranslationRecord)
	emitNotice        func(win *mygo.Window, note AppNotification)
	emitRapidProgress func(win *mygo.Window, prog ocr.RapidInstallProgress)
}

// NewService constructs the core desktop service.
func NewService() *Service {
	s := &Service{
		cfgStore:      config.NewStore(),
		ocrEngine:     ocr.NewEngine(),
		ppocrv6Engine: ocr.NewPPOCRv6Engine(),
		rapidEngine:   ocr.NewRapidEngine(),
		translator:    translate.NewService(),
		pins:          make(map[string]*pinEntry),
	}
	s.ocrEngine.Warmup()
	return s
}

// AttachWindows wires the MyGo windows and typed event emitters after App.WhenReady.
func AttachWindows(
	s *Service,
	mainWin *mygo.Window,
	overlayWin *mygo.Window,
	emitOverlay func(*mygo.Window, CaptureSession),
	emitRecord func(*mygo.Window, TranslationRecord),
	emitNotice func(*mygo.Window, AppNotification),
	emitRapidProgress func(*mygo.Window, ocr.RapidInstallProgress),
) {
	s.mu.Lock()
	s.mainWin = mainWin
	s.overlayWin = overlayWin
	s.emitOverlay = emitOverlay
	s.emitRecord = emitRecord
	s.emitNotice = emitNotice
	s.emitRapidProgress = emitRapidProgress
	s.mu.Unlock()
}

// MarkQuitting permits windows to close and tears down background workers.
func MarkQuitting(s *Service) {
	s.quitting.Store(true)
}

// IsQuitting reports whether the application is shutting down.
func IsQuitting(s *Service) bool {
	return s.quitting.Load()
}

// Shutdown cleans up global hotkeys and warm OCR workers.
func Shutdown(s *Service) {
	mygo.GlobalShortcut.UnregisterAll()
	s.ocrEngine.Close()
	s.ppocrv6Engine.Close()
	s.rapidEngine.Close()
}

// ShowMainWindow brings the main studio window to the foreground.
func (s *Service) ShowMainWindow() {
	s.mu.RLock()
	w := s.mainWin
	s.mu.RUnlock()
	if w != nil {
		w.Show()
		w.Focus()
	}
}

// RegisterHotkeys registers or re-registers all global shortcuts from current config.
func (s *Service) RegisterHotkeys() HotkeyStatus {
	cfg := s.cfgStore.Get()
	mygo.GlobalShortcut.UnregisterAll()

	var warns []string
	registerOne := func(acc, desc string, fn func()) string {
		acc = strings.TrimSpace(acc)
		if acc == "" {
			return ""
		}
		if err := mygo.GlobalShortcut.RegisterWith(acc, mygo.GlobalShortcutOptions{Description: desc}, fn); err != nil {
			warns = append(warns, fmt.Sprintf("%s (%s): %v", desc, acc, err))
			return ""
		}
		return acc
	}

	capAcc := registerOne(cfg.ShortcutCapture, "区域截图", func() {
		go func() { _ = s.StartCapture("capture", false) }()
	})
	trAcc := registerOne(cfg.ShortcutTranslate, "截图翻译", func() {
		go func() { _ = s.StartCapture("translate", false) }()
	})
	capPinAcc := registerOne(cfg.ShortcutCapturePin, "截图贴图", func() {
		go func() { _ = s.StartCapture("pin", false) }()
	})
	pinAcc := registerOne(cfg.ShortcutPin, "剪贴板贴图", func() {
		go func() {
			if _, err := s.PinFromClipboard(); err != nil {
				s.notify("error", err.Error())
			}
		}()
	})

	status := HotkeyStatus{
		Capture:    capAcc,
		Translate:  trAcc,
		CapturePin: capPinAcc,
		Pin:        pinAcc,
		Warnings:   strings.Join(warns, "；"),
	}
	s.mu.Lock()
	s.hotkeyStatus = status
	s.mu.Unlock()
	return status
}

// GetHotkeyStatus returns current global shortcut registration info.
func (s *Service) GetHotkeyStatus() HotkeyStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hotkeyStatus
}

// GetConfig returns the persisted user configuration synced with live Windows auto-start state.
func (s *Service) GetConfig() config.Config {
	cfg := s.cfgStore.Get()
	cfg.AutoStart = autostart.IsEnabled()
	return cfg
}

// GetConfigPath returns the config file location on disk.
func (s *Service) GetConfigPath() string {
	return s.cfgStore.Path()
}

// SaveConfig persists updated preferences, updates Windows auto-start, and refreshes global shortcuts.
func (s *Service) SaveConfig(cfg config.Config) (config.Config, error) {
	if err := autostart.SetEnabled(cfg.AutoStart); err != nil {
		return cfg, err
	}
	saved, err := s.cfgStore.Save(cfg)
	if err != nil {
		return saved, err
	}
	saved.AutoStart = autostart.IsEnabled()
	s.RegisterHotkeys()
	return saved, nil
}

// SetAutoStart immediately toggles Windows login auto-start (silent tray mode).
func (s *Service) SetAutoStart(enabled bool) (bool, error) {
	if err := autostart.SetEnabled(enabled); err != nil {
		return autostart.IsEnabled(), err
	}
	cfg := s.cfgStore.Get()
	cfg.AutoStart = enabled
	_, _ = s.cfgStore.Save(cfg)
	return autostart.IsEnabled(), nil
}

// SetOnboardingCompleted persists whether the first-run guided tour has been completed.
func (s *Service) SetOnboardingCompleted(completed bool) error {
	cfg := s.cfgStore.Get()
	cfg.OnboardingCompleted = completed
	_, err := s.cfgStore.Save(cfg)
	return err
}

// TestLLMConnection sends a quick probe to verify custom OpenAI-compatible API settings.
func (s *Service) TestLLMConnection(ctx context.Context, cfg config.Config) (string, error) {
	return s.translator.TestLLM(ctx, cfg)
}

// TestVisionConnection verifies the dedicated Vision LLM configuration.
func (s *Service) TestVisionConnection(ctx context.Context, cfg config.Config) (string, error) {
	return s.translator.TestVisionConnection(ctx, cfg)
}

// GetPPOCRv6Status 检查纯 Go 直调 ONNX Runtime + PP-OCRv6 离线引擎的就绪状态。
func (s *Service) GetPPOCRv6Status(dirOverride string) ocr.PPOCRv6Status {
	cfg := s.cfgStore.Get()
	dir := strings.TrimSpace(dirOverride)
	if dir == "" {
		dir = cfg.PPOCRv6Dir
	}
	return ocr.InspectPPOCRv6Status(dir)
}

// PickPPOCRv6Dir 打开原生目录选择框，让用户指定包含 onnxruntime.dll 与 PP-OCRv6 ONNX 模型的目录。
func (s *Service) PickPPOCRv6Dir(ctx context.Context) (ocr.PPOCRv6Status, error) {
	cfg := s.cfgStore.Get()
	defaultDir := cfg.PPOCRv6Dir
	if defaultDir == "" {
		defaultDir = ocr.DefaultPPOCRv6Dir()
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "选择 PP-OCRv6 引擎目录（含 onnxruntime.dll、det.onnx、rec.onnx、dict.txt）",
		DefaultPath: defaultDir,
		Directory:   true,
	})
	if err != nil || len(paths) == 0 {
		return s.GetPPOCRv6Status(""), err
	}
	status := ocr.InspectPPOCRv6Status(paths[0])
	if !status.Installed {
		return status, errors.New("所选目录缺少 onnxruntime.dll、det.onnx、rec.onnx 或字典文件")
	}
	cfg.PPOCRv6Dir = status.Dir
	cfg.OCREngine = "ppocrv6"
	_, _ = s.cfgStore.Save(cfg)
	return status, nil
}

// TestPPOCRv6 生成一张中英文+代码测试图并实测纯 Go ONNX + PP-OCRv6 的识别效果与耗时。
func (s *Service) TestPPOCRv6(ctx context.Context, dirOverride string) (string, error) {
	cfg := s.cfgStore.Get()
	dir := strings.TrimSpace(dirOverride)
	if dir == "" {
		dir = cfg.PPOCRv6Dir
	}
	tmpPng := filepath.Join(os.TempDir(), fmt.Sprintf("snap_ppocrv6_test_%d.png", time.Now().UnixNano()))
	defer os.Remove(tmpPng)

	ps := `$ErrorActionPreference = "Stop"
Add-Type -AssemblyName System.Drawing
$bmp = New-Object System.Drawing.Bitmap 620, 140
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAlias
$g.Clear([System.Drawing.Color]::White)
$font = New-Object System.Drawing.Font("Microsoft YaHei", [float]22)
$g.DrawString("SnapTranslate PP-OCRv6 离线识别正常！", $font, [System.Drawing.Brushes]::Black, 20, 44)
$g.Dispose()
$bmp.Save("` + tmpPng + `", [System.Drawing.Imaging.ImageFormat]::Png)
$bmp.Dispose()`
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("生成测试图失败: %v %s", err, strings.TrimSpace(string(out)))
	}
	raw, err := os.ReadFile(tmpPng)
	if err != nil {
		return "", err
	}

	start := time.Now()
	res, err := s.ppocrv6Engine.RecognizePNG(ctx, raw, dir, true)
	if err != nil {
		return "", err
	}
	elapsed := time.Since(start).Milliseconds()
	return fmt.Sprintf("%s (%dms): %s", res.Language, elapsed, strings.TrimSpace(res.Text)), nil
}

// GetRapidOCRStatus 检查 RapidOCR-json（ONNX + PP-OCRv4）是否已安装以及可用模型状态。
func (s *Service) GetRapidOCRStatus(dirOverride, modelOverride string) ocr.RapidStatus {
	cfg := s.cfgStore.Get()
	dir := strings.TrimSpace(dirOverride)
	if dir == "" {
		dir = cfg.RapidOCRDir
	}
	model := strings.TrimSpace(modelOverride)
	if model == "" {
		model = cfg.RapidOCRModel
	}
	return ocr.InspectRapidStatus(dir, model)
}

// PickRapidOCRDir 打开原生目录选择框，让用户指定本地已解压的 RapidOCR-json 目录。
func (s *Service) PickRapidOCRDir(ctx context.Context) (ocr.RapidStatus, error) {
	cfg := s.cfgStore.Get()
	defaultDir := cfg.RapidOCRDir
	if defaultDir == "" {
		defaultDir = ocr.DefaultRapidOCRDir()
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "选择 RapidOCR-json 目录（包含 RapidOCR-json.exe）",
		DefaultPath: defaultDir,
		Directory:   true,
	})
	if err != nil || len(paths) == 0 {
		return s.GetRapidOCRStatus("", ""), err
	}
	chosen := paths[0]
	status := ocr.InspectRapidStatus(chosen, cfg.RapidOCRModel)
	if !status.Installed {
		return status, errors.New("所选目录中未找到 RapidOCR-json.exe 或 models 文件夹")
	}
	cfg.RapidOCRDir = status.Dir
	cfg.RapidOCRModel = status.ActiveModel
	_, _ = s.cfgStore.Save(cfg)
	return status, nil
}

// InstallRapidOCR 一键下载并解压官方 RapidOCR-json v0.2.0（ONNX + PP-OCRv4）离线包，并通过事件实时推送进度。
func (s *Service) InstallRapidOCR(ctx context.Context) (ocr.RapidStatus, error) {
	destDir := ocr.DefaultRapidOCRDir()
	status, err := ocr.DownloadAndInstallRapidOCR(ctx, destDir, func(prog ocr.RapidInstallProgress) {
		s.mu.RLock()
		mainW := s.mainWin
		emit := s.emitRapidProgress
		s.mu.RUnlock()
		if mainW != nil && emit != nil {
			emit(mainW, prog)
		}
	})
	if err != nil {
		s.mu.RLock()
		mainW := s.mainWin
		emit := s.emitRapidProgress
		s.mu.RUnlock()
		if mainW != nil && emit != nil {
			emit(mainW, ocr.RapidInstallProgress{
				Stage:   "error",
				Percent: 0,
				Message: err.Error(),
			})
		}
		return status, err
	}

	cfg := s.cfgStore.Get()
	cfg.RapidOCRDir = status.Dir
	cfg.RapidOCRModel = status.ActiveModel
	cfg.OCREngine = "rapidocr"
	_, _ = s.cfgStore.Save(cfg)
	return status, nil
}

// TestRapidOCR 生成一张中英文测试图并调用 RapidOCR-json 实测离线识别准确率与耗时。
func (s *Service) TestRapidOCR(ctx context.Context, dirOverride, modelOverride string) (string, error) {
	cfg := s.cfgStore.Get()
	dir := strings.TrimSpace(dirOverride)
	if dir == "" {
		dir = cfg.RapidOCRDir
	}
	model := strings.TrimSpace(modelOverride)
	if model == "" {
		model = cfg.RapidOCRModel
	}

	tmpPng := filepath.Join(os.TempDir(), fmt.Sprintf("snap_rapid_test_%d.png", time.Now().UnixNano()))
	defer os.Remove(tmpPng)

	ps := `$ErrorActionPreference = "Stop"
Add-Type -AssemblyName System.Drawing
$bmp = New-Object System.Drawing.Bitmap 520, 120
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAlias
$g.Clear([System.Drawing.Color]::White)
$font = New-Object System.Drawing.Font("Microsoft YaHei", [float]22)
$g.DrawString("SnapTranslate PP-OCRv4 正常", $font, [System.Drawing.Brushes]::Black, 24, 38)
$g.Dispose()
$bmp.Save("` + tmpPng + `", [System.Drawing.Imaging.ImageFormat]::Png)
$bmp.Dispose()`
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("生成测试图失败: %v %s", err, strings.TrimSpace(string(out)))
	}
	raw, err := os.ReadFile(tmpPng)
	if err != nil {
		return "", err
	}

	start := time.Now()
	res, err := s.rapidEngine.RecognizePNG(ctx, raw, dir, model, true)
	if err != nil {
		return "", err
	}
	elapsed := time.Since(start).Milliseconds()
	return fmt.Sprintf("%s (%dms): %s", res.Language, elapsed, strings.TrimSpace(res.Text)), nil
}

// StartCapture freezes the active monitor and opens the fullscreen screenshot overlay.
// If hideMain is true, the main window is hidden briefly before capture so it does not obstruct the shot.
func (s *Service) StartCapture(mode string, hideMain bool) error {
	if mode != "translate" && mode != "pin" {
		mode = "capture"
	}

	s.mu.Lock()
	if s.capturing || s.overlayVisible {
		s.mu.Unlock()
		return nil
	}
	s.capturing = true
	mainW := s.mainWin
	ovW := s.overlayWin
	emitOv := s.emitOverlay
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.capturing = false
		s.mu.Unlock()
	}()

	if hideMain && mainW != nil {
		mainW.Hide()
		time.Sleep(180 * time.Millisecond)
	}

	cursor := mygo.Screen.CursorScreenPoint()
	disp := mygo.Screen.DisplayNearestPoint(cursor)
	if disp.Bounds.Width <= 0 || disp.Bounds.Height <= 0 {
		disp = mygo.Screen.PrimaryDisplay()
	}

	shot, err := capture.CaptureActiveMonitor()
	if err != nil {
		return fmt.Errorf("截屏失败: %w", err)
	}

	session := CaptureSession{
		SessionID:    fmt.Sprintf("cap-%d-%d", time.Now().UnixMilli(), s.seq.Add(1)),
		Mode:         mode,
		ImageDataURL: capture.EncodeDataURL(shot.PNG),
		PhysWidth:    shot.PhysWidth,
		PhysHeight:   shot.PhysHeight,
		DisplayX:     disp.Bounds.X,
		DisplayY:     disp.Bounds.Y,
		DisplayW:     disp.Bounds.Width,
		DisplayH:     disp.Bounds.Height,
		InitCursorX:  shot.CursorX,
		InitCursorY:  shot.CursorY,
		Scale:        shot.Scale,
		Windows:      shot.Windows,
	}

	s.mu.Lock()
	s.currentSession = &session
	s.captureOriginX = shot.PhysX
	s.captureOriginY = shot.PhysY
	s.overlayVisible = true
	s.mu.Unlock()

	if ovW != nil {
		ovW.SetBounds(mygo.Rectangle{
			X:      disp.Bounds.X,
			Y:      disp.Bounds.Y,
			Width:  disp.Bounds.Width,
			Height: disp.Bounds.Height,
		})
		if emitOv != nil {
			emitOv(ovW, session)
		}
		// Fallback show timer in case frontend ready callback is delayed.
		sid := session.SessionID
		go func() {
			time.Sleep(240 * time.Millisecond)
			s.mu.RLock()
			stillSame := s.overlayVisible && s.currentSession != nil && s.currentSession.SessionID == sid
			s.mu.RUnlock()
			if stillSame {
				ovW.Show()
				ovW.Focus()
			}
		}()
	}
	return nil
}

// GetCurrentCapture returns the latest active capture session for the overlay window.
func (s *Service) GetCurrentCapture() *CaptureSession {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.currentSession == nil {
		return nil
	}
	cp := *s.currentSession
	return &cp
}

// NotifyOverlayReady is called by the overlay page right after painting the captured frame
// so the window appears instantaneously without any white/black flash.
func (s *Service) NotifyOverlayReady(sessionID string) {
	s.mu.RLock()
	ovW := s.overlayWin
	ok := s.overlayVisible && s.currentSession != nil && s.currentSession.SessionID == sessionID
	s.mu.RUnlock()
	if ok && ovW != nil {
		mygo.App.Focus()
		ovW.Show()
		ovW.Focus()
	}
}

// GetOverlayCursorPos returns the real-time cursor position relative to the active capture
// monitor so the crosshair tracks immediately even before the first click on Windows.
func (s *Service) GetOverlayCursorPos() CursorPos {
	s.mu.RLock()
	sess := s.currentSession
	ox, oy := s.captureOriginX, s.captureOriginY
	s.mu.RUnlock()
	if sess == nil {
		return CursorPos{X: -1, Y: -1}
	}
	px, py, ok := capture.CursorPhysicalPos()
	if !ok {
		return CursorPos{X: -1, Y: -1}
	}
	return CursorPos{
		X: max(0, min(sess.PhysWidth-1, px-ox)),
		Y: max(0, min(sess.PhysHeight-1, py-oy)),
	}
}

// CloseOverlay hides the screenshot overlay and clears the active session.
func (s *Service) CloseOverlay() {
	s.mu.Lock()
	s.overlayVisible = false
	ovW := s.overlayWin
	s.mu.Unlock()
	if ovW != nil {
		ovW.Hide()
	}
}

// CopyImageToClipboard writes a PNG data URL onto the Windows clipboard as CF_DIB + PNG.
func (s *Service) CopyImageToClipboard(imageDataURL string) error {
	pngBytes, err := capture.DecodeDataURL(imageDataURL)
	if err != nil {
		return err
	}
	return clipboard.WriteImagePNG(pngBytes)
}

// CopyTextToClipboard writes UTF-8 text onto the Windows clipboard.
func (s *Service) CopyTextToClipboard(text string) error {
	return clipboard.WriteText(text)
}

// PickSaveDir opens a native Windows directory picker for choosing the screenshot save folder.
func (s *Service) PickSaveDir(ctx context.Context, currentDir string) (string, error) {
	dir := strings.TrimSpace(currentDir)
	if dir == "" {
		dir = s.cfgStore.Get().SaveDir
	}
	if dir != "" {
		if _, err := os.Stat(dir); err != nil {
			_ = os.MkdirAll(dir, 0o755)
		}
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "选择截图保存目录",
		DefaultPath: dir,
		Directory:   true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// OpenSaveDir opens the configured screenshot save folder in Windows Explorer.
func (s *Service) OpenSaveDir(dir string) error {
	target := strings.TrimSpace(dir)
	if target == "" {
		target = s.cfgStore.Get().SaveDir
	}
	if target == "" {
		return errors.New("未设置保存目录")
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	return exec.Command("explorer.exe", target).Start()
}

// SaveImageDialog opens a native Windows save dialog and writes the PNG image.
func (s *Service) SaveImageDialog(ctx context.Context, imageDataURL string, suggestedName string) (string, error) {
	pngBytes, err := capture.DecodeDataURL(imageDataURL)
	if err != nil {
		return "", err
	}
	cfg := s.cfgStore.Get()
	_ = os.MkdirAll(cfg.SaveDir, 0o755)
	if strings.TrimSpace(suggestedName) == "" {
		suggestedName = fmt.Sprintf("SnapTranslate_%s.png", time.Now().Format("20060102_150405"))
	}
	defaultPath := filepath.Join(cfg.SaveDir, suggestedName)

	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "保存截图",
		DefaultPath: defaultPath,
		Filters: []mygo.FileFilter{
			{Name: "PNG 图片", Extensions: []string{"png"}},
		},
	})
	if err != nil || path == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".png") {
		path += ".png"
	}
	if err := os.WriteFile(path, pngBytes, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// PickImageFile reads a local image file and returns its PNG data URL so the frontend
// can run the bundled PP-OCRv4 engine (or fallback OCR) consistently.
func (s *Service) PickImageFile(ctx context.Context) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: mygo.CallerWindow(ctx),
		Title:  "选择要翻译的图片",
		Filters: []mygo.FileFilter{
			{Name: "图片文件", Extensions: []string{"png", "jpg", "jpeg", "bmp", "webp"}},
		},
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		return "", fmt.Errorf("读取图片失败: %w", err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("不支持的图片格式: %w", err)
	}
	pngBytes, err := capture.EncodePNG(img)
	if err != nil {
		return "", err
	}
	return capture.EncodeDataURL(pngBytes), nil
}

// ReadClipboardImageDataURL returns the current clipboard image as a PNG data URL.
func (s *Service) ReadClipboardImageDataURL() (string, error) {
	pngBytes, err := clipboard.ReadImagePNG()
	if err != nil {
		return "", err
	}
	return capture.EncodeDataURL(pngBytes), nil
}

// PickImageFileAndTranslate lets the user pick a local image file and runs OCR + translation.
func (s *Service) PickImageFileAndTranslate(ctx context.Context) (*TranslationRecord, error) {
	dataURL, err := s.PickImageFile(ctx)
	if err != nil || dataURL == "" {
		return nil, err
	}
	return s.TranslateImage(ctx, TranslateImageRequest{
		ImageDataURL:  dataURL,
		SaveToHistory: true,
		FocusMain:     true,
	})
}

// TranslateClipboardImage reads an image from the clipboard and runs OCR + translation.
func (s *Service) TranslateClipboardImage(ctx context.Context) (*TranslationRecord, error) {
	dataURL, err := s.ReadClipboardImageDataURL()
	if err != nil {
		return nil, err
	}
	return s.TranslateImage(ctx, TranslateImageRequest{
		ImageDataURL:  dataURL,
		SaveToHistory: true,
		FocusMain:     true,
	})
}

// TranslateExtractedBlocks translates OCR text blocks produced by the bundled offline PP-OCRv4 engine.
func (s *Service) TranslateExtractedBlocks(ctx context.Context, req TranslateExtractedRequest) (*TranslationRecord, error) {
	cfg := s.cfgStore.Get()
	srcLang := req.SourceLang
	if srcLang == "" {
		srcLang = cfg.SourceLang
	}
	tgtLang := req.TargetLang
	if tgtLang == "" {
		tgtLang = cfg.TargetLang
	}

	ocrLabel := req.OCRLanguage
	if ocrLabel == "" {
		ocrLabel = "PP-OCRv4"
	}

	blocks := make([]ocr.TextBlock, len(req.Blocks))
	copy(blocks, req.Blocks)

	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if t := strings.TrimSpace(b.Text); t != "" {
			parts = append(parts, t)
		}
	}

	rec := TranslationRecord{
		ID:           fmt.Sprintf("tr-%d-%d", time.Now().UnixMilli(), s.seq.Add(1)),
		CreatedAt:    time.Now().Format("15:04:05"),
		ImageDataURL: req.ImageDataURL,
		ImageWidth:   req.ImageWidth,
		ImageHeight:  req.ImageHeight,
		SourceLang:   srcLang,
		TargetLang:   tgtLang,
		OCRLanguage:  ocrLabel,
		SourceText:   strings.Join(parts, "\n"),
		Blocks:       blocks,
	}

	if len(blocks) > 0 {
		texts := make([]string, len(blocks))
		for i, b := range blocks {
			texts[i] = b.Text
		}
		trRes, err := s.translator.TranslateBlocks(ctx, texts, srcLang, tgtLang, cfg, req.EngineOverride)
		if err != nil {
			return nil, fmt.Errorf("翻译失败: %w", err)
		}
		rec.DetectedLang = trRes.DetectedLang
		rec.TargetLang = trRes.TargetLang
		rec.Provider = trRes.Provider
		rec.TranslatedText = trRes.FullText
		for i := range rec.Blocks {
			if i < len(trRes.Items) {
				rec.Blocks[i].Translated = trRes.Items[i]
			}
		}
	} else {
		rec.Provider = "未识别到文字"
	}

	if cfg.AutoCopyResult && rec.TranslatedText != "" {
		_ = clipboard.WriteText(rec.TranslatedText)
	}
	if req.SaveToHistory {
		s.pushHistory(rec)
	}
	if req.FocusMain {
		s.ShowMainWindow()
	}
	return &rec, nil
}

// TranslateImageWithVision handles Vision LLM screenshot translation:
// - If VisionDirectTranslate is true: single-step transcription + translation by the Vision LLM.
// - If VisionDirectTranslate is false: high-accuracy Vision LLM OCR transcription followed by
//   the user's selected translation engine (e.g. Bing / Youdao / Google / DeepSeek LLM).
func (s *Service) TranslateImageWithVision(ctx context.Context, req TranslateImageRequest) (*TranslationRecord, error) {
	cfg := s.cfgStore.Get()
	srcLang := req.SourceLang
	if srcLang == "" {
		srcLang = cfg.SourceLang
	}
	tgtLang := req.TargetLang
	if tgtLang == "" {
		tgtLang = cfg.TargetLang
	}
	var w, h int
	if raw, err := capture.DecodeDataURL(req.ImageDataURL); err == nil {
		if ic, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
			w, h = ic.Width, ic.Height
		}
	}

	var rec TranslationRecord
	if cfg.VisionDirectTranslate {
		vres, err := s.translator.TranslateImageWithVision(ctx, req.ImageDataURL, tgtLang, cfg)
		if err != nil {
			return nil, err
		}
		rec = TranslationRecord{
			ID:             fmt.Sprintf("vis-%d-%d", time.Now().UnixMilli(), s.seq.Add(1)),
			CreatedAt:      time.Now().Format("15:04:05"),
			ImageDataURL:   req.ImageDataURL,
			ImageWidth:     w,
			ImageHeight:    h,
			SourceLang:     "auto",
			DetectedLang:   "auto",
			TargetLang:     vres.TargetLang,
			Provider:       vres.Provider,
			OCRLanguage:    "AI Vision (" + vres.Model + ")",
			SourceText:     vres.SourceText,
			TranslatedText: vres.TranslatedText,
		}
	} else {
		sourceText, mdl, err := s.translator.ExtractTextWithVision(ctx, req.ImageDataURL, cfg)
		if err != nil {
			return nil, err
		}
		rec = TranslationRecord{
			ID:           fmt.Sprintf("vis-%d-%d", time.Now().UnixMilli(), s.seq.Add(1)),
			CreatedAt:    time.Now().Format("15:04:05"),
			ImageDataURL: req.ImageDataURL,
			ImageWidth:   w,
			ImageHeight:  h,
			SourceLang:   srcLang,
			TargetLang:   tgtLang,
			OCRLanguage:  "AI OCR (" + mdl + ")",
			SourceText:   sourceText,
		}
		if strings.TrimSpace(sourceText) != "" {
			trRes, err := s.translator.TranslateBlocks(ctx, []string{sourceText}, srcLang, tgtLang, cfg, req.EngineOverride)
			if err != nil {
				return nil, fmt.Errorf("翻译失败: %w", err)
			}
			rec.DetectedLang = trRes.DetectedLang
			rec.TargetLang = trRes.TargetLang
			rec.Provider = trRes.Provider
			rec.TranslatedText = trRes.FullText
		} else {
			rec.Provider = "未识别到文字"
		}
	}

	if cfg.AutoCopyResult && rec.TranslatedText != "" {
		_ = clipboard.WriteText(rec.TranslatedText)
	}
	if req.SaveToHistory {
		s.pushHistory(rec)
	}
	if req.FocusMain {
		s.ShowMainWindow()
	}
	return &rec, nil
}

// UpdatePinTranslation stores translated blocks/text back into an open floating pin window.
func (s *Service) UpdatePinTranslation(id string, blocks []ocr.TextBlock, sourceText, translatedText string) (*PinState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.pins[id]
	if !ok {
		return nil, errors.New("贴图已关闭")
	}
	entry.state.Blocks = blocks
	entry.state.SourceText = sourceText
	entry.state.TranslatedText = translatedText
	if len(blocks) > 0 {
		entry.state.ViewMode = "inplace"
	} else {
		entry.state.ViewMode = "bilingual"
	}
	cp := entry.state
	return &cp, nil
}

// TranslateImage runs Windows offline OCR and translates every text block while preserving
// bounding coordinates for in-place overlay rendering.
func (s *Service) TranslateImage(ctx context.Context, req TranslateImageRequest) (*TranslationRecord, error) {
	pngBytes, err := capture.DecodeDataURL(req.ImageDataURL)
	if err != nil {
		return nil, fmt.Errorf("无效的图片数据: %w", err)
	}
	cfg := s.cfgStore.Get()
	srcLang := req.SourceLang
	if srcLang == "" {
		srcLang = cfg.SourceLang
	}
	tgtLang := req.TargetLang
	if tgtLang == "" {
		tgtLang = cfg.TargetLang
	}

	var (
		ocrRes *ocr.Result
	)
	if cfg.OCREngine == "ppocrv6" && ocr.InspectPPOCRv6Status(cfg.PPOCRv6Dir).Installed {
		ocrRes, err = s.ppocrv6Engine.RecognizePNG(ctx, pngBytes, cfg.PPOCRv6Dir, cfg.MergeParagraphs)
		if err != nil {
			// 若 PP-OCRv6 推理异常，自动平滑回退到 Windows 系统离线 OCR
			ocrRes, err = s.ocrEngine.RecognizePNG(ctx, pngBytes, srcLang, cfg.MergeParagraphs)
			if err != nil {
				return nil, fmt.Errorf("OCR 识别失败: %w", err)
			}
		}
	} else if cfg.OCREngine == "rapidocr" && ocr.InspectRapidStatus(cfg.RapidOCRDir, cfg.RapidOCRModel).Installed {
		ocrRes, err = s.rapidEngine.RecognizePNG(ctx, pngBytes, cfg.RapidOCRDir, cfg.RapidOCRModel, cfg.MergeParagraphs)
		if err != nil {
			// 若 RapidOCR 意外失败，自动平滑回退到 Windows 系统离线 OCR，保证截图翻译不中断
			ocrRes, err = s.ocrEngine.RecognizePNG(ctx, pngBytes, srcLang, cfg.MergeParagraphs)
			if err != nil {
				return nil, fmt.Errorf("OCR 识别失败: %w", err)
			}
		}
	} else {
		ocrRes, err = s.ocrEngine.RecognizePNG(ctx, pngBytes, srcLang, cfg.MergeParagraphs)
		if err != nil {
			return nil, fmt.Errorf("OCR 识别失败: %w", err)
		}
	}

	rec := TranslationRecord{
		ID:           fmt.Sprintf("tr-%d-%d", time.Now().UnixMilli(), s.seq.Add(1)),
		CreatedAt:    time.Now().Format("15:04:05"),
		ImageDataURL: req.ImageDataURL,
		ImageWidth:   ocrRes.ImageWidth,
		ImageHeight:  ocrRes.ImageHeight,
		SourceLang:   srcLang,
		TargetLang:   tgtLang,
		OCRLanguage:  ocrRes.Language,
		SourceText:   ocrRes.Text,
		Blocks:       ocrRes.Blocks,
	}

	if len(ocrRes.Blocks) > 0 {
		texts := make([]string, len(ocrRes.Blocks))
		for i, b := range ocrRes.Blocks {
			texts[i] = b.Text
		}
		trRes, err := s.translator.TranslateBlocks(ctx, texts, srcLang, tgtLang, cfg, req.EngineOverride)
		if err != nil {
			return nil, fmt.Errorf("翻译失败: %w", err)
		}
		rec.DetectedLang = trRes.DetectedLang
		rec.TargetLang = trRes.TargetLang
		rec.Provider = trRes.Provider
		rec.TranslatedText = trRes.FullText
		for i := range rec.Blocks {
			if i < len(trRes.Items) {
				rec.Blocks[i].Translated = trRes.Items[i]
			}
		}
	} else {
		rec.Provider = "未识别到文字"
		rec.TranslatedText = ""
	}

	if cfg.AutoCopyResult && rec.TranslatedText != "" {
		_ = clipboard.WriteText(rec.TranslatedText)
	}

	if req.SaveToHistory {
		s.pushHistory(rec)
	}

	if req.FocusMain {
		s.ShowMainWindow()
	}

	return &rec, nil
}

// RetranslateBlocks re-translates edited text or existing OCR blocks with a new target language or engine.
func (s *Service) RetranslateBlocks(ctx context.Context, req RetranslateRequest) (*TranslationRecord, error) {
	cfg := s.cfgStore.Get()
	srcLang := req.SourceLang
	if srcLang == "" {
		srcLang = cfg.SourceLang
	}
	tgtLang := req.TargetLang
	if tgtLang == "" {
		tgtLang = cfg.TargetLang
	}

	blocks := req.Blocks
	var inputs []string
	if len(blocks) > 0 {
		inputs = make([]string, len(blocks))
		for i, b := range blocks {
			inputs[i] = b.Text
		}
	} else if strings.TrimSpace(req.SourceText) != "" {
		inputs = []string{strings.TrimSpace(req.SourceText)}
	} else {
		return nil, errors.New("没有可翻译的文本")
	}

	trRes, err := s.translator.TranslateBlocks(ctx, inputs, srcLang, tgtLang, cfg, req.EngineOverride)
	if err != nil {
		return nil, err
	}

	updatedBlocks := make([]ocr.TextBlock, len(blocks))
	copy(updatedBlocks, blocks)
	for i := range updatedBlocks {
		if i < len(trRes.Items) {
			updatedBlocks[i].Translated = trRes.Items[i]
		}
	}

	rec := &TranslationRecord{
		ID:             req.RecordID,
		CreatedAt:      time.Now().Format("15:04:05"),
		SourceLang:     srcLang,
		DetectedLang:   trRes.DetectedLang,
		TargetLang:     trRes.TargetLang,
		Provider:       trRes.Provider,
		SourceText:     strings.Join(inputs, "\n"),
		TranslatedText: trRes.FullText,
		Blocks:         updatedBlocks,
	}

	// Update existing history entry if present.
	if req.RecordID != "" {
		s.mu.Lock()
		for i := range s.history {
			if s.history[i].ID == req.RecordID {
				s.history[i].SourceLang = rec.SourceLang
				s.history[i].DetectedLang = rec.DetectedLang
				s.history[i].TargetLang = rec.TargetLang
				s.history[i].Provider = rec.Provider
				s.history[i].SourceText = rec.SourceText
				s.history[i].TranslatedText = rec.TranslatedText
				s.history[i].Blocks = rec.Blocks
				rec.ImageDataURL = s.history[i].ImageDataURL
				rec.ImageWidth = s.history[i].ImageWidth
				rec.ImageHeight = s.history[i].ImageHeight
				break
			}
		}
		s.mu.Unlock()
	}
	return rec, nil
}

// GetHistory returns recent screenshot translation records (newest first).
func (s *Service) GetHistory() []TranslationRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TranslationRecord, len(s.history))
	copy(out, s.history)
	return out
}

// ClearHistory removes all stored in-memory history items.
func (s *Service) ClearHistory() {
	s.mu.Lock()
	s.history = nil
	s.mu.Unlock()
}

// DeleteHistoryItem removes a single translation record by ID and returns the remaining list.
func (s *Service) DeleteHistoryItem(id string) []TranslationRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	filtered := make([]TranslationRecord, 0, len(s.history))
	for _, item := range s.history {
		if item.ID != id {
			filtered = append(filtered, item)
		}
	}
	s.history = filtered
	out := make([]TranslationRecord, len(s.history))
	copy(out, s.history)
	return out
}

func (s *Service) pushHistory(rec TranslationRecord) {
	s.mu.Lock()
	s.history = append([]TranslationRecord{rec}, s.history...)
	if len(s.history) > 30 {
		s.history = s.history[:30]
	}
	mainW := s.mainWin
	emit := s.emitRecord
	s.mu.Unlock()

	if mainW != nil && emit != nil {
		emit(mainW, rec)
	}
}

// TranslatePlainText translates user-typed text directly (for studio text translation mode).
func (s *Service) TranslatePlainText(ctx context.Context, text, sourceLang, targetLang, engineOverride string) (*TranslationRecord, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("请输入要翻译的文本")
	}
	cfg := s.cfgStore.Get()
	if sourceLang == "" {
		sourceLang = cfg.SourceLang
	}
	if targetLang == "" {
		targetLang = cfg.TargetLang
	}
	trRes, err := s.translator.TranslateBlocks(ctx, []string{text}, sourceLang, targetLang, cfg, engineOverride)
	if err != nil {
		return nil, err
	}
	rec := &TranslationRecord{
		ID:             fmt.Sprintf("txt-%d-%d", time.Now().UnixMilli(), s.seq.Add(1)),
		CreatedAt:      time.Now().Format("15:04:05"),
		SourceLang:     sourceLang,
		DetectedLang:   trRes.DetectedLang,
		TargetLang:     trRes.TargetLang,
		Provider:       trRes.Provider,
		SourceText:     text,
		TranslatedText: trRes.FullText,
	}
	if cfg.AutoCopyResult && rec.TranslatedText != "" {
		_ = clipboard.WriteText(rec.TranslatedText)
	}
	return rec, nil
}

// --- Floating Pin Windows ---

// PinToolbarHeight is the fixed height (in DIPs) reserved above the pinned image
// so the menu bar sits completely outside the image without covering any pixels.
const PinToolbarHeight = 36

// CreatePin opens a frameless always-on-top floating window displaying a screenshot or translation.
func (s *Service) CreatePin(req PinRequest) (string, error) {
	if req.ImageDataURL == "" {
		return "", errors.New("缺少贴图数据")
	}

	imgW, imgH := req.Width, req.Height
	if imgW <= 0 || imgH <= 0 {
		if raw, err := capture.DecodeDataURL(req.ImageDataURL); err == nil {
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
				imgW, imgH = cfg.Width, cfg.Height
			}
		}
	}
	if imgW <= 0 {
		imgW = 420
	}
	if imgH <= 0 {
		imgH = 260
	}

	// Fit huge pins nicely within the current display while preserving exact image aspect ratio.
	disp := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	maxW := 1040
	maxH := 720
	if disp.WorkArea.Width > 0 {
		maxW = int(float64(disp.WorkArea.Width) * 0.80)
		maxH = int(float64(disp.WorkArea.Height)*0.80) - PinToolbarHeight
	}
	if imgW > maxW || imgH > maxH {
		ratio := min(float64(maxW)/float64(imgW), float64(maxH)/float64(imgH))
		imgW = max(240, int(float64(imgW)*ratio))
		imgH = max(80, int(float64(imgH)*ratio))
	}

	// Ensure window is wide enough to show the external top bar cleanly.
	winW := max(320, imgW)
	winH := max(90, imgH) + PinToolbarHeight

	id := fmt.Sprintf("pin-%d-%d", time.Now().UnixMilli(), s.seq.Add(1))
	viewMode := req.ViewMode
	if viewMode == "" {
		if len(req.Blocks) > 0 && req.TranslatedText != "" {
			viewMode = "inplace"
		} else {
			viewMode = "image"
		}
	}

	state := PinState{
		ID:             id,
		ImageDataURL:   req.ImageDataURL,
		Width:          imgW,
		Height:         imgH,
		Blocks:         req.Blocks,
		SourceText:     req.SourceText,
		TranslatedText: req.TranslatedText,
		ViewMode:       viewMode,
		Opacity:        1.0,
	}

	opts := mygo.WindowOptions{
		Title:           "SnapTranslate 贴图",
		URL:             fmt.Sprintf("/#/pin?id=%s", id),
		Width:           winW,
		Height:          winH,
		MinWidth:        300,
		MinHeight:       80 + PinToolbarHeight,
		Frameless:       true,
		AlwaysOnTop:     true,
		SkipTaskbar:     true,
		CornerRadius:    10,
		BackgroundColor: "#ffffff",
	}
	if req.X > 0 || req.Y > 0 {
		// Shift window up by PinToolbarHeight so the pinned image stays aligned in place
		// while the external menu bar sits cleanly above it.
		posY := max(disp.WorkArea.Y, req.Y-PinToolbarHeight)
		opts.Position = &mygo.Point{X: req.X, Y: posY}
	}

	// Register state before opening window so initial fetch succeeds immediately.
	s.mu.Lock()
	s.pins[id] = &pinEntry{state: state}
	s.mu.Unlock()

	win := mygo.NewWindow(opts)
	win.OnClosed(func() {
		s.mu.Lock()
		delete(s.pins, id)
		s.mu.Unlock()
	})

	s.mu.Lock()
	if entry, ok := s.pins[id]; ok {
		entry.win = win
	}
	s.mu.Unlock()

	return id, nil
}

// PinFromClipboard reads the image currently on the clipboard and pins it on screen.
func (s *Service) PinFromClipboard() (string, error) {
	pngBytes, err := clipboard.ReadImagePNG()
	if err != nil {
		return "", err
	}
	var w, h int
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(pngBytes)); err == nil {
		w, h = cfg.Width, cfg.Height
	}
	return s.CreatePin(PinRequest{
		ImageDataURL: capture.EncodeDataURL(pngBytes),
		Width:        w,
		Height:       h,
		ViewMode:     "image",
	})
}

// GetPinState returns the state of a floating pin window by ID.
func (s *Service) GetPinState(id string) (*PinState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.pins[id]
	if !ok {
		return nil, errors.New("贴图已关闭")
	}
	cp := entry.state
	return &cp, nil
}

// TranslatePin runs OCR + translation on an existing pin window and updates its state.
func (s *Service) TranslatePin(ctx context.Context, id string, targetLang string) (*PinState, error) {
	s.mu.RLock()
	entry, ok := s.pins[id]
	if !ok {
		s.mu.RUnlock()
		return nil, errors.New("贴图不存在")
	}
	imgURL := entry.state.ImageDataURL
	s.mu.RUnlock()

	rec, err := s.TranslateImage(ctx, TranslateImageRequest{
		ImageDataURL:  imgURL,
		TargetLang:    targetLang,
		SaveToHistory: true,
		FocusMain:     false,
	})
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok = s.pins[id]
	if !ok {
		return nil, errors.New("贴图已关闭")
	}
	entry.state.Blocks = rec.Blocks
	entry.state.SourceText = rec.SourceText
	entry.state.TranslatedText = rec.TranslatedText
	if len(rec.Blocks) > 0 {
		entry.state.ViewMode = "inplace"
	} else {
		entry.state.ViewMode = "bilingual"
	}
	cp := entry.state
	return &cp, nil
}

// ResizePin resizes a floating pin window proportionally around its top-left corner.
func (s *Service) ResizePin(id string, width, height int) {
	s.mu.RLock()
	entry, ok := s.pins[id]
	s.mu.RUnlock()
	if !ok || entry.win == nil {
		return
	}
	b := entry.win.Bounds()
	w := max(300, min(1600, width))
	h := max(80+PinToolbarHeight, min(1100, height))
	entry.win.SetBounds(mygo.Rectangle{X: b.X, Y: b.Y, Width: w, Height: h})
}

// SetPinOpacity updates the translucency of a floating pin window (0.3 ~ 1.0).
func (s *Service) SetPinOpacity(id string, opacity float64) float64 {
	if opacity < 0.3 {
		opacity = 0.3
	}
	if opacity > 1.0 {
		opacity = 1.0
	}
	s.mu.Lock()
	entry, ok := s.pins[id]
	if ok {
		entry.state.Opacity = opacity
	}
	s.mu.Unlock()
	if ok && entry.win != nil {
		entry.win.SetOpacity(opacity)
	}
	return opacity
}

// ClosePin closes a specific floating pin window.
func (s *Service) ClosePin(id string) {
	s.mu.Lock()
	entry, ok := s.pins[id]
	delete(s.pins, id)
	s.mu.Unlock()
	if ok && entry.win != nil {
		entry.win.Close()
	}
}

// CloseAllPins closes all open floating pin windows.
func (s *Service) CloseAllPins() {
	s.mu.Lock()
	list := make([]*mygo.Window, 0, len(s.pins))
	for id, entry := range s.pins {
		if entry.win != nil {
			list = append(list, entry.win)
		}
		delete(s.pins, id)
	}
	s.mu.Unlock()
	for _, w := range list {
		w.Close()
	}
}

func (s *Service) notify(level, msg string) {
	s.mu.RLock()
	w := s.mainWin
	fn := s.emitNotice
	s.mu.RUnlock()
	if w != nil && fn != nil {
		fn(w, AppNotification{Level: level, Message: msg})
	}
}
