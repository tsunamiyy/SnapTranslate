//go:build windows

package ocr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unicode"

	"golang.org/x/image/draw"

	"snap-translate/internal/capture"
)

// TextBlock represents a recognized text line or merged paragraph with bounding coordinates.
type TextBlock struct {
	Text       string  `json:"text"`
	Translated string  `json:"translated"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	BgColor    string  `json:"bgColor"`
	FgColor    string  `json:"fgColor"`
	LineCount  int     `json:"lineCount"`
}

// Result contains the full OCR output for an image.
type Result struct {
	Text        string      `json:"text"`
	Blocks      []TextBlock `json:"blocks"`
	ImageWidth  int         `json:"imageWidth"`
	ImageHeight int         `json:"imageHeight"`
	Language    string      `json:"language"`
}

// Engine manages a warm, hidden PowerShell WinRT OCR worker process so repeated
// screenshot OCR requests complete in ~100ms offline with zero API keys.
type Engine struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Scanner
	closed bool
}

const winrtOCRWorkerScript = `
$ErrorActionPreference = "Stop"
[Console]::InputEncoding  = [System.Text.Encoding]::UTF8
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

Add-Type -AssemblyName System.Runtime.WindowsRuntime
$asTaskGeneric = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq "AsTask" -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -like "IAsyncOperation*"
})[0]

function Await($WinRtTask, $ResultType) {
    $asTask = $asTaskGeneric.MakeGenericMethod($ResultType)
    $netTask = $asTask.Invoke($null, @($WinRtTask))
    $netTask.Wait(-1) | Out-Null
    return $netTask.Result
}

[Windows.Storage.StorageFile, Windows.Storage, ContentType=WindowsRuntime] | Out-Null
[Windows.Graphics.Imaging.BitmapDecoder, Windows.Graphics.Imaging, ContentType=WindowsRuntime] | Out-Null
[Windows.Media.Ocr.OcrEngine, Windows.Media.Ocr, ContentType=WindowsRuntime] | Out-Null
[Windows.Globalization.Language, Windows.Globalization, ContentType=WindowsRuntime] | Out-Null

$defaultEngine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages()
if ($null -eq $defaultEngine) {
    $avail = [Windows.Media.Ocr.OcrEngine]::AvailableRecognizerLanguages
    if ($avail.Count -gt 0) {
        $defaultEngine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($avail[0])
    }
}
$engineCache = @{}

function Get-OcrEngine([string]$langTag) {
    if ([string]::IsNullOrWhiteSpace($langTag) -or $langTag -eq "auto") {
        return $defaultEngine
    }
    if ($engineCache.ContainsKey($langTag)) {
        return $engineCache[$langTag]
    }
    try {
        $lang = New-Object Windows.Globalization.Language($langTag)
        if ([Windows.Media.Ocr.OcrEngine]::IsLanguageSupported($lang)) {
            $eng = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($lang)
            if ($null -ne $eng) {
                $engineCache[$langTag] = $eng
                return $eng
            }
        }
    } catch {}
    return $defaultEngine
}

[Console]::Out.WriteLine('{"ready":true}')
[Console]::Out.Flush()

while ($null -ne ($line = [Console]::In.ReadLine())) {
    if ([string]::IsNullOrWhiteSpace($line)) { continue }
    try {
        $req = $line | ConvertFrom-Json
        $imgPath = [string]$req.path
        $langTag = [string]$req.lang
        $eng = Get-OcrEngine $langTag
        if ($null -eq $eng) {
            throw "Windows OCR engine is unavailable on this machine."
        }
        $file = Await ([Windows.Storage.StorageFile]::GetFileFromPathAsync($imgPath)) ([Windows.Storage.StorageFile])
        $stream = Await ($file.OpenAsync([Windows.Storage.FileAccessMode]::Read)) ([Windows.Storage.Streams.IRandomAccessStream])
        try {
            $decoder = Await ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
            $sbmp = Await ($decoder.GetSoftwareBitmapAsync()) ([Windows.Graphics.Imaging.SoftwareBitmap])
            $res = Await ($eng.RecognizeAsync($sbmp)) ([Windows.Media.Ocr.OcrResult])
            $linesOut = @()
            foreach ($ocrLine in $res.Lines) {
                $minX = 999999.0; $minY = 999999.0; $maxX = 0.0; $maxY = 0.0
                foreach ($w in $ocrLine.Words) {
                    $r = $w.BoundingRect
                    if ($r.X -lt $minX) { $minX = $r.X }
                    if ($r.Y -lt $minY) { $minY = $r.Y }
                    if (($r.X + $r.Width) -gt $maxX) { $maxX = $r.X + $r.Width }
                    if (($r.Y + $r.Height) -gt $maxY) { $maxY = $r.Y + $r.Height }
                }
                if ($maxX -gt $minX -and $maxY -gt $minY) {
                    $linesOut += [PSCustomObject]@{
                        text   = $ocrLine.Text
                        x      = [math]::Round($minX, 2)
                        y      = [math]::Round($minY, 2)
                        width  = [math]::Round($maxX - $minX, 2)
                        height = [math]::Round($maxY - $minY, 2)
                    }
                }
            }
            $resp = [PSCustomObject]@{
                ok       = $true
                language = $eng.RecognizerLanguage.LanguageTag
                lines    = @($linesOut)
            }
            [Console]::Out.WriteLine(($resp | ConvertTo-Json -Depth 5 -Compress))
            [Console]::Out.Flush()
        } finally {
            if ($null -ne $stream) { $stream.Dispose() }
        }
    } catch {
        $errObj = [PSCustomObject]@{
            ok    = $false
            error = $_.Exception.Message
        }
        [Console]::Out.WriteLine(($errObj | ConvertTo-Json -Depth 3 -Compress))
        [Console]::Out.Flush()
    }
}
`

// NewEngine creates a lazily initialized Windows OCR engine.
func NewEngine() *Engine {
	return &Engine{}
}

// Warmup starts the hidden WinRT OCR worker in the background.
func (e *Engine) Warmup() {
	go func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if !e.closed {
			_ = e.ensureWorkerLocked()
		}
	}()
}

// Close shuts down the background OCR worker cleanly.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.stopWorkerLocked()
}

func (e *Engine) stopWorkerLocked() {
	if e.stdin != nil {
		_ = e.stdin.Close()
		e.stdin = nil
	}
	if e.cmd != nil && e.cmd.Process != nil {
		_ = e.cmd.Process.Kill()
		_, _ = e.cmd.Process.Wait()
	}
	e.cmd = nil
	e.stdout = nil
}

func (e *Engine) ensureWorkerLocked() error {
	if e.cmd != nil && e.stdin != nil && e.stdout != nil {
		return nil
	}

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", winrtOCRWorkerScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("ocr stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("ocr stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start windows ocr worker: %w", err)
	}

	scanner := bufio.NewScanner(stdoutPipe)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	if !scanner.Scan() {
		_ = cmd.Process.Kill()
		return errors.New("windows ocr worker exited before ready")
	}

	e.cmd = cmd
	e.stdin = stdin
	e.stdout = scanner
	return nil
}

type workerRequest struct {
	Path string `json:"path"`
	Lang string `json:"lang"`
}

type workerLine struct {
	Text   string  `json:"text"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type workerResponse struct {
	OK       bool         `json:"ok"`
	Language string       `json:"language"`
	Lines    []workerLine `json:"lines"`
	Error    string       `json:"error"`
}

// RecognizePNG performs offline Windows OCR on a PNG image, returning both
// full cleaned text and per-line/paragraph blocks with sampled colors.
func (e *Engine) RecognizePNG(ctx context.Context, pngBytes []byte, langHint string, mergeParagraphs bool) (*Result, error) {
	if len(pngBytes) == 0 {
		return nil, errors.New("空图像数据")
	}

	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("解码图片失败: %w", err)
	}
	origW := img.Bounds().Dx()
	origH := img.Bounds().Dy()

	// Preprocess: upscale small crops 2x and add a 24px sampled background border padding
	// so edge characters and tight UI labels are not missed by Windows OCR.
	scale := 1.0
	if origW < 1000 && origH < 1000 && origW*2 <= 2600 && origH*2 <= 2600 {
		scale = 2.0
	}
	const pad = 24
	scaledW := int(math.Round(float64(origW) * scale))
	scaledH := int(math.Round(float64(origH) * scale))

	bgColor := sampleImageCornerColor(img)
	work := image.NewRGBA(image.Rect(0, 0, scaledW+pad*2, scaledH+pad*2))
	draw.Draw(work, work.Bounds(), &image.Uniform{C: bgColor}, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(
		work,
		image.Rect(pad, pad, pad+scaledW, pad+scaledH),
		img,
		img.Bounds(),
		draw.Over,
		nil,
	)

	var ocrBuf bytes.Buffer
	ocrBytes := pngBytes
	usedPad := 0.0
	if err := png.Encode(&ocrBuf, work); err == nil {
		ocrBytes = ocrBuf.Bytes()
		usedPad = float64(pad)
	} else {
		scale = 1.0
	}

	tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("snap_translate_ocr_%d.png", os.Getpid()))
	if err := os.WriteFile(tmpPath, ocrBytes, 0o600); err != nil {
		return nil, fmt.Errorf("写入临时OCR图片失败: %w", err)
	}
	defer os.Remove(tmpPath)

	resp, err := e.callWorker(ctx, tmpPath, mapOCRLangTag(langHint))
	if err != nil {
		return nil, err
	}

	rawBlocks := make([]TextBlock, 0, len(resp.Lines))
	for _, ln := range resp.Lines {
		cleaned := cleanOCRText(ln.Text)
		if cleaned == "" {
			continue
		}
		bx := math.Max(0, (ln.X-usedPad)/scale)
		by := math.Max(0, (ln.Y-usedPad)/scale)
		bw := math.Min(float64(origW)-bx, ln.Width/scale)
		bh := math.Min(float64(origH)-by, ln.Height/scale)
		if bw < 2 || bh < 2 {
			continue
		}
		// Filter out tiny square UI icon false-positives (e.g. "@" or "0" on 16x16 sidebar icons)
		if len([]rune(cleaned)) <= 2 && bw <= bh*1.5 && bh <= 30 && isIconNoise(cleaned) {
			continue
		}
		bg, fg := capture.SampleBoxColors(img, int(bx), int(by), int(bw), int(bh))
		rawBlocks = append(rawBlocks, TextBlock{
			Text:      cleaned,
			X:         math.Round(bx*10) / 10,
			Y:         math.Round(by*10) / 10,
			Width:     math.Round(bw*10) / 10,
			Height:    math.Round(bh*10) / 10,
			BgColor:   bg,
			FgColor:   fg,
			LineCount: 1,
		})
	}

	// Sort top-to-bottom, left-to-right.
	sort.Slice(rawBlocks, func(i, j int) bool {
		if math.Abs(rawBlocks[i].Y-rawBlocks[j].Y) > math.Min(rawBlocks[i].Height, rawBlocks[j].Height)*0.5 {
			return rawBlocks[i].Y < rawBlocks[j].Y
		}
		return rawBlocks[i].X < rawBlocks[j].X
	})

	blocks := rawBlocks
	if mergeParagraphs && len(rawBlocks) > 1 {
		blocks = mergeAdjacentParagraphs(rawBlocks, img)
	}

	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		parts = append(parts, b.Text)
	}

	return &Result{
		Text:        strings.Join(parts, "\n"),
		Blocks:      blocks,
		ImageWidth:  origW,
		ImageHeight: origH,
		Language:    resp.Language,
	}, nil
}

func (e *Engine) callWorker(ctx context.Context, imgPath, lang string) (*workerResponse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return nil, errors.New("OCR engine closed")
	}

	for attempt := 0; attempt < 2; attempt++ {
		if err := e.ensureWorkerLocked(); err != nil {
			return nil, err
		}

		payload, _ := json.Marshal(workerRequest{Path: imgPath, Lang: lang})
		if _, err := e.stdin.Write(append(payload, '\n')); err != nil {
			e.stopWorkerLocked()
			continue
		}

		type scanResult struct {
			line string
			ok   bool
		}
		ch := make(chan scanResult, 1)
		go func(sc *bufio.Scanner) {
			ok := sc.Scan()
			ch <- scanResult{line: sc.Text(), ok: ok}
		}(e.stdout)

		select {
		case <-ctx.Done():
			e.stopWorkerLocked()
			return nil, ctx.Err()
		case sr := <-ch:
			if !sr.ok {
				e.stopWorkerLocked()
				continue
			}
			var resp workerResponse
			if err := json.Unmarshal([]byte(sr.line), &resp); err != nil {
				return nil, fmt.Errorf("解析 OCR 响应失败: %w", err)
			}
			if !resp.OK {
				return nil, errors.New(resp.Error)
			}
			return &resp, nil
		}
	}
	return nil, errors.New("Windows OCR 进程无响应，请重试")
}

func mapOCRLangTag(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "zh", "zh-cn", "zh-hans":
		return "zh-Hans-CN"
	case "zh-tw", "zh-hant":
		return "zh-Hant-TW"
	case "en", "en-us":
		return "en-US"
	case "ja", "ja-jp":
		return "ja"
	case "ko", "ko-kr":
		return "ko"
	default:
		return "auto"
	}
}

// cleanOCRText removes spurious spaces inserted by Windows OCR between CJK characters
// while keeping natural spacing between Latin words.
func cleanOCRText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == ' ' && i > 0 && i+1 < len(runes) {
			prev := runes[i-1]
			next := runes[i+1]
			if isCJKOrPunct(prev) && isCJKOrPunct(next) {
				continue
			}
		}
		out.WriteRune(r)
	}
	return strings.TrimSpace(out.String())
}

func isCJKOrPunct(r rune) bool {
	if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) {
		return true
	}
	switch r {
	case '，', '。', '！', '？', '：', '；', '、', '（', '）', '《', '》', '“', '”', '【', '】':
		return true
	}
	return false
}

// mergeAdjacentParagraphs groups visually aligned lines into natural paragraph blocks
// so translations preserve sentence context and in-place overlays look clean.
func mergeAdjacentParagraphs(lines []TextBlock, img image.Image) []TextBlock {
	var merged []TextBlock
	for _, cur := range lines {
		if len(merged) == 0 {
			merged = append(merged, cur)
			continue
		}
		last := &merged[len(merged)-1]
		lastBottom := last.Y + last.Height
		lineH := last.Height / float64(max(1, last.LineCount))
		gap := cur.Y - lastBottom

		lastLooksLikeProse := last.Width >= 180 && len([]rune(last.Text)) >= 14
		sameHeight := cur.Height <= lineH*1.35 && lineH <= cur.Height*1.35
		closeVertically := gap >= -lineH*0.2 && gap <= lineH*0.45
		leftAligned := math.Abs(cur.X-last.X) <= math.Max(lineH*1.2, 18)
		horizontalOverlap := math.Min(last.X+last.Width, cur.X+cur.Width) - math.Max(last.X, cur.X) > math.Min(last.Width, cur.Width)*0.55

		if lastLooksLikeProse && sameHeight && closeVertically && leftAligned && horizontalOverlap {
			sep := " "
			if endsWithCJK(last.Text) && startsWithCJK(cur.Text) {
				sep = ""
			}
			last.Text = last.Text + sep + cur.Text
			minX := math.Min(last.X, cur.X)
			minY := math.Min(last.Y, cur.Y)
			maxX := math.Max(last.X+last.Width, cur.X+cur.Width)
			maxY := math.Max(last.Y+last.Height, cur.Y+cur.Height)
			last.X = math.Round(minX*10) / 10
			last.Y = math.Round(minY*10) / 10
			last.Width = math.Round((maxX-minX)*10) / 10
			last.Height = math.Round((maxY-minY)*10) / 10
			last.LineCount++
			last.BgColor, last.FgColor = capture.SampleBoxColors(img, int(last.X), int(last.Y), int(last.Width), int(last.Height))
			continue
		}
		merged = append(merged, cur)
	}
	return merged
}

func endsWithCJK(s string) bool {
	rs := []rune(s)
	return len(rs) > 0 && isCJKOrPunct(rs[len(rs)-1])
}

func startsWithCJK(s string) bool {
	rs := []rune(s)
	return len(rs) > 0 && isCJKOrPunct(rs[0])
}

func sampleImageCornerColor(img image.Image) color.RGBA {
	b := img.Bounds()
	if b.Empty() {
		return color.RGBA{R: 255, G: 255, B: 255, A: 255}
	}
	pts := [][2]int{
		{b.Min.X, b.Min.Y},
		{b.Max.X - 1, b.Min.Y},
		{b.Min.X, b.Max.Y - 1},
		{b.Max.X - 1, b.Max.Y - 1},
	}
	var r, g, bl int
	for _, p := range pts {
		c := color.RGBAModel.Convert(img.At(p[0], p[1])).(color.RGBA)
		r += int(c.R)
		g += int(c.G)
		bl += int(c.B)
	}
	return color.RGBA{R: uint8(r / 4), G: uint8(g / 4), B: uint8(bl / 4), A: 255}
}

func isIconNoise(s string) bool {
	for _, r := range s {
		switch r {
		case '@', '0', 'O', 'o', 'C', 'c', 'P', 'Z', '_', '-', '|', '/', '\\', '•', '·', '○', '●', '□', '■':
			continue
		default:
			return false
		}
	}
	return true
}
