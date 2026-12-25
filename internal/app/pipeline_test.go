package app_test

import (
	"context"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"snap-translate/internal/capture"
	"snap-translate/internal/config"
	"snap-translate/internal/ocr"
	"snap-translate/internal/translate"
)

func TestCaptureActiveMonitor(t *testing.T) {
	shot, err := capture.CaptureActiveMonitor()
	if err != nil {
		t.Fatalf("CaptureActiveMonitor failed: %v", err)
	}
	if shot.PhysWidth <= 0 || shot.PhysHeight <= 0 || len(shot.PNG) == 0 {
		t.Fatalf("invalid capture output: %dx%d png=%d", shot.PhysWidth, shot.PhysHeight, len(shot.PNG))
	}
	if len(shot.Windows) == 0 {
		t.Fatalf("expected at least 1 detected window/monitor rect, got 0")
	}
	t.Logf("Captured active monitor: %dx%d (scale=%.2f, windows=%d, png=%d bytes)", shot.PhysWidth, shot.PhysHeight, shot.Scale, len(shot.Windows), len(shot.PNG))
}

func TestOCRAndFreeTranslatePipeline(t *testing.T) {
	// Generate a crisp test PNG with English text using Windows System.Drawing.
	tmpImg := filepath.Join(t.TempDir(), "sample_en.png")
	ps := `$ErrorActionPreference = "Stop"
Add-Type -AssemblyName System.Drawing
$bmp = New-Object System.Drawing.Bitmap 640, 180
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAlias
$g.Clear([System.Drawing.Color]::White)
$font = New-Object System.Drawing.Font("Segoe UI", [float]28)
$g.DrawString("SnapTranslate works great!", $font, [System.Drawing.Brushes]::Black, 30, 55)
$g.Dispose()
$bmp.Save("` + tmpImg + `", [System.Drawing.Imaging.ImageFormat]::Png)
$bmp.Dispose()`

	if out, err := exec.Command("powershell.exe", "-NoProfile", "-Command", ps).CombinedOutput(); err != nil {
		t.Fatalf("failed to generate sample image: %v (%s)", err, string(out))
	}

	// Read PNG bytes
	imgBytes, err := os.ReadFile(tmpImg)
	if err != nil {
		t.Fatalf("read sample image: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	eng := ocr.NewEngine()
	defer eng.Close()

	ocrRes, err := eng.RecognizePNG(ctx, imgBytes, "auto", true)
	if err != nil {
		t.Fatalf("OCR RecognizePNG failed: %v", err)
	}
	t.Logf("OCR Text=%q Blocks=%d Lang=%s", ocrRes.Text, len(ocrRes.Blocks), ocrRes.Language)
	if len(ocrRes.Blocks) == 0 || !strings.Contains(strings.ToLower(ocrRes.Text), "great") {
		t.Fatalf("unexpected OCR output: %+v", ocrRes)
	}

	trSvc := translate.NewService()
	texts := make([]string, len(ocrRes.Blocks))
	for i, b := range ocrRes.Blocks {
		texts[i] = b.Text
	}
	trRes, err := trSvc.TranslateBlocks(ctx, texts, "auto", "smart", config.DefaultConfig(), "free")
	if err != nil {
		t.Fatalf("TranslateBlocks failed: %v", err)
	}
	t.Logf("Translated (%s, %s -> %s): %q", trRes.Provider, trRes.DetectedLang, trRes.TargetLang, trRes.FullText)
	if trRes.Provider == "" || trRes.Provider == "none" {
		t.Fatalf("expected a valid free translation provider, got %q", trRes.Provider)
	}
	if len(trRes.Items) != len(texts) || strings.TrimSpace(trRes.FullText) == "" {
		t.Fatalf("unexpected translation result: %+v", trRes)
	}
}

func TestSampleBoxColors(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, color.RGBA{R: 15, G: 23, B: 42, A: 255})
		}
	}
	bg, fg := capture.SampleBoxColors(img, 10, 10, 60, 20)
	if bg != "#0f172a" || fg != "#f8fafc" {
		t.Fatalf("expected dark bg (#0f172a) and light fg (#f8fafc), got bg=%s fg=%s", bg, fg)
	}
}

func TestYoudaoFreeTranslate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	trSvc := translate.NewService()
	res, err := trSvc.TranslateBlocks(ctx, []string{"About", "Appearance", "Shortcuts"}, "en", "zh-CN", config.DefaultConfig(), "youdao")
	if err != nil {
		t.Fatalf("Youdao translate failed: %v", err)
	}
	t.Logf("Youdao (%s): %v", res.Provider, res.Items)
	if res.Provider != "有道免费翻译" || len(res.Items) != 3 {
		t.Fatalf("unexpected youdao output: %+v", res)
	}
}
