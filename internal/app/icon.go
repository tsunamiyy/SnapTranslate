package app

import _ "embed"

//go:embed tray_icon.png
var embeddedTrayIcon []byte

// BuildTrayIconPNG returns the 32x32 PNG icon matching the main application icon.
func BuildTrayIconPNG() []byte {
	return embeddedTrayIcon
}
