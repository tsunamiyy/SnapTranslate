//go:build windows

package capture

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")

	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procMonitorFromPoint       = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW        = user32.NewProc("GetMonitorInfoW")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procGetDpiForMonitor       = shcore.NewProc("GetDpiForMonitor")
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000
	biRGB      = 0
	dibRGB     = 0

	monitorDefaultToNearest = 2
	mdtEffectiveDPI         = 0
)

type point struct {
	X, Y int32
}

type rect struct {
	Left, Top, Right, Bottom int32
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

// ScreenShot represents a captured display image along with physical pixel geometry.
type ScreenShot struct {
	// Physical pixel origin and dimensions of the captured monitor.
	PhysX      int
	PhysY      int
	PhysWidth  int
	PhysHeight int
	CursorX    int // Cursor physical X relative to this monitor
	CursorY    int // Cursor physical Y relative to this monitor
	Scale      float64
	RGBA       *image.RGBA
	PNG        []byte
}

// CursorPhysicalPos returns the real-time physical pixel coordinates of the system cursor.
func CursorPhysicalPos() (int, int, bool) {
	var pt point
	r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if r == 0 {
		return 0, 0, false
	}
	return int(pt.X), int(pt.Y), true
}

// CaptureActiveMonitor captures the full physical resolution of the monitor
// currently containing the mouse cursor.
func CaptureActiveMonitor() (*ScreenShot, error) {
	var pt point
	r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if r == 0 {
		return CaptureVirtualScreen()
	}

	// On 64-bit Windows, POINT (two int32s) is passed packed into a single 64-bit argument.
	packed := uint64(uint32(pt.X)) | (uint64(uint32(pt.Y)) << 32)
	hMon, _, _ := procMonitorFromPoint.Call(uintptr(packed), monitorDefaultToNearest)
	if hMon == 0 {
		return CaptureVirtualScreen()
	}

	var mi monitorInfo
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
	if ok == 0 {
		return CaptureVirtualScreen()
	}

	scale := 1.0
	if procGetDpiForMonitor.Find() == nil {
		var dpiX, dpiY uint32
		hr, _, _ := procGetDpiForMonitor.Call(
			hMon,
			mdtEffectiveDPI,
			uintptr(unsafe.Pointer(&dpiX)),
			uintptr(unsafe.Pointer(&dpiY)),
		)
		if hr == 0 && dpiX > 0 {
			scale = float64(dpiX) / 96.0
		}
	}

	x := int(mi.RcMonitor.Left)
	y := int(mi.RcMonitor.Top)
	w := int(mi.RcMonitor.Right - mi.RcMonitor.Left)
	h := int(mi.RcMonitor.Bottom - mi.RcMonitor.Top)

	rgba, err := CaptureRect(x, y, w, h)
	if err != nil {
		return nil, err
	}
	pngBytes, err := EncodePNG(rgba)
	if err != nil {
		return nil, err
	}
	return &ScreenShot{
		PhysX:      x,
		PhysY:      y,
		PhysWidth:  w,
		PhysHeight: h,
		CursorX:    max(0, min(w-1, int(pt.X)-x)),
		CursorY:    max(0, min(h-1, int(pt.Y)-y)),
		Scale:      scale,
		RGBA:       rgba,
		PNG:        pngBytes,
	}, nil
}

// CaptureVirtualScreen captures the entire virtual desktop across all monitors.
func CaptureVirtualScreen() (*ScreenShot, error) {
	x, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	y, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	w, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)

	ix, iy, iw, ih := int(int32(x)), int(int32(y)), int(int32(w)), int(int32(h))
	rgba, err := CaptureRect(ix, iy, iw, ih)
	if err != nil {
		return nil, err
	}
	pngBytes, err := EncodePNG(rgba)
	if err != nil {
		return nil, err
	}
	return &ScreenShot{
		PhysX:      ix,
		PhysY:      iy,
		PhysWidth:  iw,
		PhysHeight: ih,
		Scale:      1.0,
		RGBA:       rgba,
		PNG:        pngBytes,
	}, nil
}

// CaptureRect captures a physical pixel rectangle from the desktop DC.
func CaptureRect(x, y, width, height int) (*image.RGBA, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid capture dimensions: %dx%d", width, height)
	}

	hdcScreen, _, err := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, fmt.Errorf("GetDC failed: %w", err)
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, err := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed: %w", err)
	}
	defer procDeleteDC.Call(hdcMem)

	hBitmap, _, err := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(width), uintptr(height))
	if hBitmap == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap failed: %w", err)
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	defer procSelectObject.Call(hdcMem, oldObj)

	res, _, err := procBitBlt.Call(
		hdcMem,
		0, 0,
		uintptr(width), uintptr(height),
		hdcScreen,
		uintptr(int32(x)), uintptr(int32(y)),
		srcCopy|captureBlt,
	)
	if res == 0 {
		return nil, fmt.Errorf("BitBlt failed: %w", err)
	}

	var bi bitmapInfo
	bi.BmiHeader = bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       int32(width),
		BiHeight:      -int32(height), // top-down DIB
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: biRGB,
	}

	buf := make([]byte, width*height*4)
	lines, _, err := procGetDIBits.Call(
		hdcMem,
		hBitmap,
		0,
		uintptr(height),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)),
		dibRGB,
	)
	if lines == 0 {
		return nil, fmt.Errorf("GetDIBits failed: %w", err)
	}

	// Convert BGRA to RGBA in-place.
	for i := 0; i < len(buf); i += 4 {
		buf[i], buf[i+2] = buf[i+2], buf[i]
		buf[i+3] = 255
	}

	return &image.RGBA{
		Pix:    buf,
		Stride: width * 4,
		Rect:   image.Rect(0, 0, width, height),
	}, nil
}

// EncodePNG encodes an RGBA image with fast compression for low-latency screenshot transfer.
func EncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeDataURL decodes a "data:image/png;base64,..." string into raw bytes.
func DecodeDataURL(dataURL string) ([]byte, error) {
	idx := bytes.IndexByte([]byte(dataURL), ',')
	raw := dataURL
	if idx >= 0 {
		raw = dataURL[idx+1:]
	}
	if raw == "" {
		return nil, errors.New("empty image payload")
	}
	return base64.StdEncoding.DecodeString(raw)
}

// EncodeDataURL encodes PNG bytes as a data URL.
func EncodeDataURL(pngBytes []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
}

// SampleBoxColors estimates background and foreground colors around an OCR box
// so in-place translation can paint over original text cleanly.
func SampleBoxColors(img image.Image, x, y, w, h int) (bgHex, fgHex string) {
	bounds := img.Bounds()
	if w <= 0 || h <= 0 || bounds.Empty() {
		return "#ffffff", "#111827"
	}

	// Sample border pixels around the box to estimate the background color.
	var rSum, gSum, bSum, count int64
	samplePoint := func(px, py int) {
		if px < bounds.Min.X {
			px = bounds.Min.X
		}
		if px >= bounds.Max.X {
			px = bounds.Max.X - 1
		}
		if py < bounds.Min.Y {
			py = bounds.Min.Y
		}
		if py >= bounds.Max.Y {
			py = bounds.Max.Y - 1
		}
		c := color.RGBAModel.Convert(img.At(px, py)).(color.RGBA)
		rSum += int64(c.R)
		gSum += int64(c.G)
		bSum += int64(c.B)
		count++
	}

	stepX := max(1, w/8)
	topY := y - 2
	botY := y + h + 2
	for px := x; px <= x+w; px += stepX {
		samplePoint(px, topY)
		samplePoint(px, botY)
	}
	stepY := max(1, h/4)
	leftX := x - 2
	rightX := x + w + 2
	for py := y; py <= y+h; py += stepY {
		samplePoint(leftX, py)
		samplePoint(rightX, py)
	}

	if count == 0 {
		return "#ffffff", "#111827"
	}
	br := uint8(rSum / count)
	bg := uint8(gSum / count)
	bb := uint8(bSum / count)
	bgHex = fmt.Sprintf("#%02x%02x%02x", br, bg, bb)

	// Perceived luminance chooses crisp high-contrast foreground text color.
	lum := 0.299*float64(br) + 0.587*float64(bg) + 0.114*float64(bb)
	if lum < 140 {
		fgHex = "#f8fafc"
	} else {
		fgHex = "#0f172a"
	}
	return bgHex, fgHex
}
