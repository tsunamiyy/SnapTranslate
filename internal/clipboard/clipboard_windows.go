//go:build windows

package clipboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procOpenClipboard             = user32.NewProc("OpenClipboard")
	procCloseClipboard            = user32.NewProc("CloseClipboard")
	procEmptyClipboard            = user32.NewProc("EmptyClipboard")
	procSetClipboardData          = user32.NewProc("SetClipboardData")
	procGetClipboardData          = user32.NewProc("GetClipboardData")
	procIsClipboardFormatAvail    = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFormatW  = user32.NewProc("RegisterClipboardFormatW")
	procGlobalAlloc               = kernel32.NewProc("GlobalAlloc")
	procGlobalLock                = kernel32.NewProc("GlobalLock")
	procGlobalUnlock              = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                = kernel32.NewProc("GlobalSize")
	procGlobalFree                = kernel32.NewProc("GlobalFree")
	procRtlMoveMemory             = kernel32.NewProc("RtlMoveMemory")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

func registerPNGFormat() uintptr {
	name, _ := syscall.UTF16PtrFromString("PNG")
	r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(name)))
	return r
}

func allocClipboardBytes(data []byte) (uintptr, error) {
	if len(data) == 0 {
		return 0, errors.New("empty clipboard buffer")
	}
	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if hMem == 0 {
		return 0, fmt.Errorf("GlobalAlloc failed: %w", err)
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return 0, fmt.Errorf("GlobalLock failed: %w", err)
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	procGlobalUnlock.Call(hMem)
	return hMem, nil
}

// WriteText writes UTF-8 text to the Windows clipboard as CF_UNICODETEXT.
func WriteText(text string) error {
	encoded := utf16.Encode([]rune(text + "\x00"))
	raw := make([]byte, len(encoded)*2)
	for i, u := range encoded {
		binary.LittleEndian.PutUint16(raw[i*2:], u)
	}

	ok, _, err := procOpenClipboard.Call(0)
	if ok == 0 {
		return fmt.Errorf("OpenClipboard failed: %w", err)
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()
	hMem, err := allocClipboardBytes(raw)
	if err != nil {
		return err
	}
	r, _, err := procSetClipboardData.Call(cfUnicodeText, hMem)
	if r == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData(CF_UNICODETEXT) failed: %w", err)
	}
	return nil
}

// WriteImagePNG decodes a PNG image and writes both CF_DIB (for universal Windows app
// compatibility) and PNG (for alpha-aware apps) to the Windows clipboard.
func WriteImagePNG(pngBytes []byte) error {
	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return fmt.Errorf("decode png: %w", err)
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)

	// Build 40-byte BITMAPINFOHEADER + bottom-up 32bpp BGRA DIB.
	dib := make([]byte, 40+w*h*4)
	binary.LittleEndian.PutUint32(dib[0:4], 40)             // biSize
	binary.LittleEndian.PutUint32(dib[4:8], uint32(w))      // biWidth
	binary.LittleEndian.PutUint32(dib[8:12], uint32(h))     // biHeight (positive = bottom-up)
	binary.LittleEndian.PutUint16(dib[12:14], 1)            // biPlanes
	binary.LittleEndian.PutUint16(dib[14:16], 32)           // biBitCount
	binary.LittleEndian.PutUint32(dib[16:20], 0)            // BI_RGB
	binary.LittleEndian.PutUint32(dib[20:24], uint32(w*h*4))

	dstOff := 40
	for y := h - 1; y >= 0; y-- {
		srcRow := y * rgba.Stride
		for x := 0; x < w; x++ {
			so := srcRow + x*4
			dib[dstOff] = rgba.Pix[so+2]   // B
			dib[dstOff+1] = rgba.Pix[so+1] // G
			dib[dstOff+2] = rgba.Pix[so]   // R
			dib[dstOff+3] = rgba.Pix[so+3] // A
			dstOff += 4
		}
	}

	ok, _, err := procOpenClipboard.Call(0)
	if ok == 0 {
		return fmt.Errorf("OpenClipboard failed: %w", err)
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	hDIB, err := allocClipboardBytes(dib)
	if err != nil {
		return err
	}
	r, _, err := procSetClipboardData.Call(cfDIB, hDIB)
	if r == 0 {
		procGlobalFree.Call(hDIB)
		return fmt.Errorf("SetClipboardData(CF_DIB) failed: %w", err)
	}

	// Also attach original PNG bytes if the PNG format registered cleanly.
	if cfPNG := registerPNGFormat(); cfPNG != 0 {
		if hPNG, err := allocClipboardBytes(pngBytes); err == nil {
			if r2, _, _ := procSetClipboardData.Call(cfPNG, hPNG); r2 == 0 {
				procGlobalFree.Call(hPNG)
			}
		}
	}
	return nil
}

// ReadImagePNG reads an image from the Windows clipboard and returns PNG bytes.
func ReadImagePNG() ([]byte, error) {
	ok, _, err := procOpenClipboard.Call(0)
	if ok == 0 {
		return nil, fmt.Errorf("OpenClipboard failed: %w", err)
	}
	defer procCloseClipboard.Call()

	// Prefer native PNG format when present.
	if cfPNG := registerPNGFormat(); cfPNG != 0 {
		if avail, _, _ := procIsClipboardFormatAvail.Call(cfPNG); avail != 0 {
			if data, err := readClipboardHandle(cfPNG); err == nil && len(data) > 8 {
				return data, nil
			}
		}
	}

	if avail, _, _ := procIsClipboardFormatAvail.Call(cfDIB); avail == 0 {
		return nil, errors.New("剪贴板中没有图片")
	}

	dib, err := readClipboardHandle(cfDIB)
	if err != nil {
		return nil, err
	}
	return dibToPNG(dib)
}

func readClipboardHandle(format uintptr) ([]byte, error) {
	hData, _, err := procGetClipboardData.Call(format)
	if hData == 0 {
		return nil, fmt.Errorf("GetClipboardData failed: %w", err)
	}
	size, _, _ := procGlobalSize.Call(hData)
	if size == 0 {
		return nil, errors.New("empty clipboard data")
	}
	ptr, _, err := procGlobalLock.Call(hData)
	if ptr == 0 {
		return nil, fmt.Errorf("GlobalLock failed: %w", err)
	}
	defer procGlobalUnlock.Call(hData)

	out := make([]byte, int(size))
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&out[0])), ptr, size)
	return out, nil
}

func dibToPNG(dib []byte) ([]byte, error) {
	if len(dib) < 40 {
		return nil, errors.New("invalid DIB header")
	}
	hdrSize := int(binary.LittleEndian.Uint32(dib[0:4]))
	w := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	rawH := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	bpp := int(binary.LittleEndian.Uint16(dib[14:16]))
	compression := binary.LittleEndian.Uint32(dib[16:20])

	if w <= 0 || rawH == 0 {
		return nil, errors.New("invalid DIB dimensions")
	}
	topDown := rawH < 0
	h := rawH
	if h < 0 {
		h = -h
	}
	if bpp != 24 && bpp != 32 {
		return nil, fmt.Errorf("unsupported clipboard image bit depth: %d", bpp)
	}

	pixelOff := hdrSize
	if compression == 3 && hdrSize == 40 { // BI_BITFIELDS appends 3 DWORD masks
		pixelOff += 12
	}
	bytesPerPixel := bpp / 8
	rowStride := ((w*bytesPerPixel + 3) / 4) * 4
	if pixelOff+rowStride*h > len(dib) {
		return nil, errors.New("truncated DIB pixel buffer")
	}

	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcY := h - 1 - y
		if topDown {
			srcY = y
		}
		srcRow := pixelOff + srcY*rowStride
		dstRow := y * rgba.Stride
		for x := 0; x < w; x++ {
			so := srcRow + x*bytesPerPixel
			do := dstRow + x*4
			rgba.Pix[do] = dib[so+2]   // R
			rgba.Pix[do+1] = dib[so+1] // G
			rgba.Pix[do+2] = dib[so]   // B
			rgba.Pix[do+3] = 255
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
