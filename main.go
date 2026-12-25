package main

import (
	"log"
	"os"
	"slices"

	"github.com/egoist/mygo"

	"snap-translate/internal/app"
	"snap-translate/internal/ocr"
)

// Typed Go -> Frontend event channels.
var (
	OverlayCaptureEvent    = mygo.NewEvent[app.CaptureSession]("snap:overlay-capture")
	TranslationRecordEvent = mygo.NewEvent[app.TranslationRecord]("snap:translation-record")
	NoticeEvent            = mygo.NewEvent[app.AppNotification]("snap:notice")
	RapidProgressEvent     = mygo.NewEvent[ocr.RapidInstallProgress]("snap:rapidocr-progress")
)

func main() {
	svc := app.NewService()
	mygo.Bind(svc)

	// Keep the tray app alive when all visible windows are hidden or closed.
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		app.MarkQuitting(svc)
	})
	mygo.App.OnQuit(func() {
		app.Shutdown(svc)
	})

	silentStart := slices.Contains(os.Args[1:], "--autostart")

	mygo.App.WhenReady(func() {
		mainWin := mygo.NewWindow(mygo.WindowOptions{
			Title:           "SnapTranslate",
			Width:           1120,
			Height:          740,
			MinWidth:        840,
			MinHeight:       580,
			Hidden:          silentStart,
			BackgroundColor: "#f8fafc",
			StateKey:        "main",
			URL:             "/#/main",
		})

		// Closing the main window minimizes to the system tray instead of exiting.
		mainWin.OnClose(func(e *mygo.CloseEvent) {
			if !app.IsQuitting(svc) {
				e.PreventDefault()
				mainWin.Hide()
			}
		})

		// Pre-warm a frameless always-on-top overlay window for instant zero-flicker screenshots.
		primary := mygo.Screen.PrimaryDisplay()
		ovW, ovH := 1920, 1080
		if primary.Bounds.Width > 0 && primary.Bounds.Height > 0 {
			ovW, ovH = primary.Bounds.Width, primary.Bounds.Height
		}
		overlayWin := mygo.NewWindow(mygo.WindowOptions{
			Title:           "SnapTranslate Overlay",
			URL:             "/#/overlay",
			Width:           ovW,
			Height:          ovH,
			Position:        &mygo.Point{X: primary.Bounds.X, Y: primary.Bounds.Y},
			Hidden:          true,
			Frameless:       true,
			AlwaysOnTop:     true,
			SkipTaskbar:     true,
			DisableResize:   true,
			DisableMove:     true,
			DisableShadow:   true,
			BackgroundColor: "#000000",
		})
		overlayWin.OnClose(func(e *mygo.CloseEvent) {
			if !app.IsQuitting(svc) {
				e.PreventDefault()
				svc.CloseOverlay()
			}
		})

		app.AttachWindows(
			svc,
			mainWin,
			overlayWin,
			func(w *mygo.Window, session app.CaptureSession) {
				_ = OverlayCaptureEvent.Emit(w, session)
			},
			func(w *mygo.Window, rec app.TranslationRecord) {
				_ = TranslationRecordEvent.Emit(w, rec)
			},
			func(w *mygo.Window, note app.AppNotification) {
				_ = NoticeEvent.Emit(w, note)
			},
			func(w *mygo.Window, prog ocr.RapidInstallProgress) {
				_ = RapidProgressEvent.Emit(w, prog)
			},
		)

		// Register global shortcuts (Alt+A capture, Alt+T translate, Alt+P clipboard pin).
		svc.RegisterHotkeys()

		// Create system tray icon & menu.
		trayMenu := mygo.NewMenu([]*mygo.MenuItem{
			{
				Label: "区域截图 (Alt+A)",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					go func() { _ = svc.StartCapture("capture", false) }()
				},
			},
			{
				Label: "截图翻译 (Alt+T)",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					go func() { _ = svc.StartCapture("translate", false) }()
				},
			},
			{
				Label: "截图贴图 (Alt+S)",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					go func() { _ = svc.StartCapture("pin", false) }()
				},
			},
			{
				Label: "剪贴板贴图 (Alt+P)",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					go func() { _, _ = svc.PinFromClipboard() }()
				},
			},
			mygo.Separator(),
			{
				Label: "打开主面板",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					svc.ShowMainWindow()
				},
			},
			{
				Label: "关闭所有贴图",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					svc.CloseAllPins()
				},
			},
			mygo.Separator(),
			{
				Label: "退出 SnapTranslate",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					app.MarkQuitting(svc)
					mygo.App.Quit()
				},
			},
		})

		tray, err := mygo.NewTray(mygo.TrayOptions{
			ID:      "snaptranslate-tray",
			Icon:    app.BuildTrayIconPNG(),
			ToolTip: "SnapTranslate · 截图翻译 (Alt+A / Alt+T)",
			Menu:    trayMenu,
		})
		if err != nil {
			log.Printf("tray setup warning: %v", err)
		} else {
			_ = tray
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
