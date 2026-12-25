package main

import (
	"embed"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
)

//go:embed ui
var uiFS embed.FS

func main() {
	isUninstall := slices.Contains(os.Args[1:], "--uninstall")
	if !isUninstall {
		if exe, err := os.Executable(); err == nil {
			if strings.HasPrefix(strings.ToLower(filepath.Base(exe)), "uninstall") {
				isUninstall = true
			}
		}
	}

	sub, err := fs.Sub(uiFS, "ui")
	if err != nil {
		log.Fatal(err)
	}
	mygo.SetFrontend(sub)

	svc := NewSetupService(isUninstall)
	mygo.Bind(svc)

	title := "SnapTranslate 安装程序"
	if isUninstall {
		title = "卸载 SnapTranslate"
	}

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:           title,
			Width:           540,
			Height:          560,
			DisableResize:   true,
			DisableMaximize: true,
			BackgroundColor: "#f7f7f8",
			URL:             "/",
		})
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
