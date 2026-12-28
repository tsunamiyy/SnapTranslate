//go:build windows

package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"golang.org/x/image/draw"
)

// 本文件实现纯 Go（零 CGO、零子进程、零 OpenCV）的百度 PP-OCRv6 离线推理引擎：
//   1. 检测阶段（Det）：PP-OCRv6_small_det / tiny_det（BGR + ImageNet 归一化 -> DBNet 概率图 -> 连通域与 Unclip 还原文本框）
//   2. 识别阶段（Rec）：PP-OCRv6_small_rec / tiny_rec（等比缩放到高 48px -> [-1,1] BGR 归一化 -> SVTR+CTC 贪心解码）
//   3. 排版阶段（tbpu）：接入移植自 Umi-OCR 的同行/自然段合并与原位取色算法

const (
	// PP-OCRv6 标定参数（针对桌面高清截图优化：thresh=0.32 有效隔绝文字旁 UI 图标粘连）
	ppocrDetThresh      = 0.32 // DBNet 二值化阈值（0.32 可避免文字旁小图标晕影粘连进文本框）
	ppocrDetBoxThresh   = 0.48 // 候选框平均置信度门限
	ppocrDetUnclipRatio = 1.45 // 文本框外扩倍率
	ppocrDetMaxSideLen  = 1280 // 检测阶段最长边上限（平衡高清截图小字精度与速度）
	ppocrRecImgHeight   = 48   // 识别模型固定输入高度（官方 RecResizeImg: [3, 48, W]）
	ppocrRecMaxWidth    = 3200 // 识别模型最大动态宽度
)

// PPOCRv6Status 向前端反馈本地 PP-OCRv6 ONNX 引擎的安装与就绪状态。
type PPOCRv6Status struct {
	Installed   bool   `json:"installed"`
	Dir         string `json:"dir"`
	OrtVersion  string `json:"ortVersion"`
	ModelTier   string `json:"modelTier"` // "PP-OCRv6_small" 或 "PP-OCRv6_tiny"
	DictCount   int    `json:"dictCount"`
	Message     string `json:"message"`
}

// PPOCRv6Engine 持有常驻内存的 ONNX Runtime 环境、Det/Rec 双模型会话与字符字典。
type PPOCRv6Engine struct {
	mu          sync.Mutex
	rt          *ortRuntime
	detSess     *ortSession
	recSess     *ortSession
	dict        []string
	activeDir   string
	modelTier   string
	closed      bool
}

// NewPPOCRv6Engine 创建懒加载的纯 Go PP-OCRv6 离线引擎实例。
func NewPPOCRv6Engine() *PPOCRv6Engine {
	return &PPOCRv6Engine{}
}

// DefaultPPOCRv6Dir 返回托管的 PP-OCRv6 引擎目录（%AppData%\SnapTranslate\engines\ppocrv6）。
func DefaultPPOCRv6Dir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "SnapTranslate", "engines", "ppocrv6")
}

// LocatePPOCRv6Dir 按优先级查找包含 onnxruntime.dll、det.onnx、rec.onnx 与字典文件的目录。
func LocatePPOCRv6Dir(configuredDir string) (dir, dllPath, detPath, recPath, dictPath string) {
	candidates := make([]string, 0, 6)
	if strings.TrimSpace(configuredDir) != "" {
		candidates = append(candidates, strings.TrimSpace(configuredDir))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "engines", "ppocrv6"),
			filepath.Join(exeDir, "ppocrv6"),
		)
	}
	candidates = append(candidates, DefaultPPOCRv6Dir())

	for _, root := range candidates {
		dll := firstExistingFile(root, "onnxruntime.dll")
		det := firstExistingFile(root, "det.onnx", "PP-OCRv6_small_det.onnx", "PP-OCRv6_tiny_det.onnx")
		rec := firstExistingFile(root, "rec.onnx", "PP-OCRv6_small_rec.onnx", "PP-OCRv6_tiny_rec.onnx")
		dict := firstExistingFile(root, "dict.txt", "ppocrv6_dict.txt", "rec_inference.yml", "inference.yml")
		if dll != "" && det != "" && rec != "" && dict != "" {
			return root,
				filepath.Join(root, dll),
				filepath.Join(root, det),
				filepath.Join(root, rec),
				filepath.Join(root, dict)
		}
	}
	return "", "", "", "", ""
}

// InspectPPOCRv6Status 检查 PP-OCRv6 引擎是否就绪及模型规格。
func InspectPPOCRv6Status(configuredDir string) PPOCRv6Status {
	dir, _, detPath, recPath, dictPath := LocatePPOCRv6Dir(configuredDir)
	if dir == "" {
		return PPOCRv6Status{
			Installed: false,
			Dir:       DefaultPPOCRv6Dir(),
			Message:   "未检测到 PP-OCRv6 ONNX 引擎文件（需 onnxruntime.dll + det.onnx + rec.onnx + dict.txt）",
		}
	}

	tier := "PP-OCRv6"
	if st, err := os.Stat(recPath); err == nil {
		if st.Size() > 12*1024*1024 {
			tier = "PP-OCRv6_small (50 语种)"
		} else {
			tier = "PP-OCRv6_tiny (轻量 50 语种)"
		}
	}
	_ = detPath
	dict, err := loadPPOCRv6Dict(dictPath)
	if err != nil || len(dict) == 0 {
		return PPOCRv6Status{
			Installed: false,
			Dir:       dir,
			Message:   "字典文件解析失败",
		}
	}
	return PPOCRv6Status{
		Installed: true,
		Dir:       dir,
		ModelTier: tier,
		DictCount: len(dict),
		Message:   fmt.Sprintf("已就绪 · %s（%d 字符）", tier, len(dict)),
	}
}

// Close 释放 ONNX Runtime 会话与原生资源。
func (e *PPOCRv6Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.unloadLocked()
}

func (e *PPOCRv6Engine) unloadLocked() {
	if e.detSess != nil {
		e.detSess.Close()
		e.detSess = nil
	}
	if e.recSess != nil {
		e.recSess.Close()
		e.recSess = nil
	}
	if e.rt != nil {
		e.rt.Close()
		e.rt = nil
	}
	e.dict = nil
	e.activeDir = ""
}

func (e *PPOCRv6Engine) ensureLoadedLocked(configuredDir string) error {
	if e.closed {
		return errors.New("PP-OCRv6 引擎已关闭")
	}
	dir, dllPath, detPath, recPath, dictPath := LocatePPOCRv6Dir(configuredDir)
	if dir == "" {
		return errors.New("未找到 PP-OCRv6 ONNX 模型或 onnxruntime.dll")
	}
	if e.rt != nil && e.detSess != nil && e.recSess != nil && e.activeDir == dir {
		return nil
	}
	e.unloadLocked()

	dict, err := loadPPOCRv6Dict(dictPath)
	if err != nil || len(dict) == 0 {
		return fmt.Errorf("加载 PP-OCRv6 字典失败: %w", err)
	}

	rt, err := loadOrtRuntime(dllPath)
	if err != nil {
		return err
	}

	threads := min(4, max(1, runtime.NumCPU()/2))
	detSess, err := rt.NewSession(detPath, threads)
	if err != nil {
		rt.Close()
		return fmt.Errorf("加载检测模型 det.onnx 失败: %w", err)
	}
	recSess, err := rt.NewSession(recPath, threads)
	if err != nil {
		detSess.Close()
		rt.Close()
		return fmt.Errorf("加载识别模型 rec.onnx 失败: %w", err)
	}

	tier := "PP-OCRv6"
	if st, err := os.Stat(recPath); err == nil {
		if st.Size() > 12*1024*1024 {
			tier = "PP-OCRv6_small"
		} else {
			tier = "PP-OCRv6_tiny"
		}
	}

	e.rt = rt
	e.detSess = detSess
	e.recSess = recSess
	e.dict = dict
	e.activeDir = dir
	e.modelTier = tier
	return nil
}

// RecognizePNG 使用纯 Go + onnxruntime.dll 执行 PP-OCRv6 端到端离线识字，
// 并经过 Umi-OCR tbpu 算法输出自然段落与原位覆写坐标。
func (e *PPOCRv6Engine) RecognizePNG(
	ctx context.Context,
	pngBytes []byte,
	configuredDir string,
	mergeParagraphs bool,
) (*Result, error) {
	if len(pngBytes) == 0 {
		return nil, errors.New("空图片数据")
	}
	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("解码图片失败: %w", err)
	}
	origW := img.Bounds().Dx()
	origH := img.Bounds().Dy()
	if origW <= 0 || origH <= 0 {
		return nil, errors.New("无效图片尺寸")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if err := e.ensureLoadedLocked(configuredDir); err != nil {
		return nil, err
	}

	// 1. 预处理留白：给截图四周补 24px 背景边，大幅提高贴边文字与单行截图的 DBNet 检测召回率
	pad := 24
	padded := padImageWithBackground(img, pad)

	// 2. 运行 Det 检测模型，获取所有文本行坐标框（在 padded 坐标系下）
	boxes, err := e.detectBoxesLocked(padded)
	if err != nil {
		return nil, err
	}
	if len(boxes) == 0 {
		return &Result{
			Text:        "",
			Blocks:      nil,
			ImageWidth:  origW,
			ImageHeight: origH,
			Language:    e.modelTier,
		}, nil
	}

	// 3. 逐框裁剪并送入 Rec 识别模型进行 SVTR+CTC 贪心解码
	rawBlocks := make([]TextBlock, 0, len(boxes))
	for _, bx := range boxes {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		text, score, err := e.recognizeCropLocked(padded, bx)
		if err != nil {
			continue
		}
		text = cleanOCRText(text)
		if text == "" || score < 0.35 {
			continue
		}

		// 映射回原始未留白截图坐标
		x := math.Max(0, float64(bx.Min.X-pad))
		y := math.Max(0, float64(bx.Min.Y-pad))
		x2 := math.Min(float64(origW), float64(bx.Max.X-pad))
		y2 := math.Min(float64(origH), float64(bx.Max.Y-pad))
		w := x2 - x
		h := y2 - y
		if w < 2 || h < 2 {
			continue
		}
		if w <= 22 && h <= 22 && len([]rune(text)) <= 2 && isIconNoise(text) {
			continue
		}

		rawBlocks = append(rawBlocks, TextBlock{
			Text:      text,
			X:         x,
			Y:         y,
			Width:     w,
			Height:    h,
			LineCount: 1,
		})
	}

	// 4. 调用移植自 Umi-OCR 的 tbpu 算法完成同行/自然段合并与原位背景色采样
	blocks := ProcessTextBlocks(rawBlocks, img, mergeParagraphs)
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		parts = append(parts, b.Text)
	}

	return &Result{
		Text:        strings.Join(parts, "\n"),
		Blocks:      blocks,
		ImageWidth:  origW,
		ImageHeight: origH,
		Language:    e.modelTier,
	}, nil
}

// detectBoxesLocked 执行 PP-OCRv6 Det 模型前处理、ONNX 推理与 DBPostProcess 轮廓还原。
func (e *PPOCRv6Engine) detectBoxesLocked(src *image.RGBA) ([]image.Rectangle, error) {
	srcW := src.Bounds().Dx()
	srcH := src.Bounds().Dy()

	// 计算等比缩放尺寸并对齐到 32 的整数倍（DBNet FPN 要求输入高宽为 32 的倍数）
	scale := 1.0
	maxSide := max(srcW, srcH)
	if maxSide > ppocrDetMaxSideLen {
		scale = float64(ppocrDetMaxSideLen) / float64(maxSide)
	}
	resW := int(math.Round(float64(srcW)*scale/32.0)) * 32
	resH := int(math.Round(float64(srcH)*scale/32.0)) * 32
	if resW < 32 {
		resW = 32
	}
	if resH < 32 {
		resH = 32
	}

	resized := resizeRGBA(src, resW, resH)

	// 按官方 inference.yml 构造 BGR CHW 浮点张量：mean=[0.485,0.456,0.406], std=[0.229,0.224,0.225]
	planeSize := resW * resH
	input := make([]float32, 3*planeSize)
	const (
		m0, m1, m2 = float32(0.485), float32(0.456), float32(0.406)
		s0, s1, s2 = float32(0.229), float32(0.224), float32(0.225)
	)
	for y := 0; y < resH; y++ {
		rowOff := y * resized.Stride
		dstOff := y * resW
		for x := 0; x < resW; x++ {
			p := rowOff + x*4
			r := float32(resized.Pix[p]) / 255.0
			g := float32(resized.Pix[p+1]) / 255.0
			b := float32(resized.Pix[p+2]) / 255.0
			idx := dstOff + x
			input[idx] = (b - m0) / s0
			input[planeSize+idx] = (g - m1) / s1
			input[2*planeSize+idx] = (r - m2) / s2
		}
	}

	outData, outDims, err := e.detSess.RunFloat32(input, []int64{1, 3, int64(resH), int64(resW)})
	if err != nil {
		return nil, fmt.Errorf("Det 文本检测推理失败: %w", err)
	}
	if len(outDims) < 4 {
		return nil, fmt.Errorf("异常的 Det 输出维度: %v", outDims)
	}
	mapH := int(outDims[len(outDims)-2])
	mapW := int(outDims[len(outDims)-1])
	if mapH <= 0 || mapW <= 0 || len(outData) < mapH*mapW {
		return nil, nil
	}

	return dbPostProcess(outData[:mapH*mapW], mapW, mapH, srcW, srcH), nil
}

// dbPostProcess 实现 DBNet 概率图后处理：二值化 -> 8 连通域聚类 -> 置信度过滤 -> Unclip 膨胀还原。
func dbPostProcess(probMap []float32, mapW, mapH, origW, origH int) []image.Rectangle {
	visited := make([]uint8, mapW*mapH)
	ratioX := float64(origW) / float64(mapW)
	ratioY := float64(origH) / float64(mapH)

	type pt struct{ x, y int }
	queue := make([]pt, 0, 256)
	boxes := make([]image.Rectangle, 0, 32)

	dirs := [8][2]int{
		{-1, -1}, {0, -1}, {1, -1},
		{-1, 0}, {1, 0},
		{-1, 1}, {0, 1}, {1, 1},
	}

	for sy := 0; sy < mapH; sy++ {
		for sx := 0; sx < mapW; sx++ {
			startIdx := sy*mapW + sx
			if visited[startIdx] != 0 || probMap[startIdx] < ppocrDetThresh {
				continue
			}

			// BFS 扫描单个文本区域连通分量
			visited[startIdx] = 1
			queue = queue[:0]
			queue = append(queue, pt{sx, sy})
			minX, maxX := sx, sx
			minY, maxY := sy, sy
			var probSum float64
			pixCount := 0

			for head := 0; head < len(queue); head++ {
				cur := queue[head]
				cIdx := cur.y*mapW + cur.x
				probSum += float64(probMap[cIdx])
				pixCount++
				if cur.x < minX {
					minX = cur.x
				}
				if cur.x > maxX {
					maxX = cur.x
				}
				if cur.y < minY {
					minY = cur.y
				}
				if cur.y > maxY {
					maxY = cur.y
				}

				for _, d := range dirs {
					nx, ny := cur.x+d[0], cur.y+d[1]
					if nx < 0 || ny < 0 || nx >= mapW || ny >= mapH {
						continue
					}
					nIdx := ny*mapW + nx
					if visited[nIdx] == 0 && probMap[nIdx] >= ppocrDetThresh {
						visited[nIdx] = 1
						queue = append(queue, pt{nx, ny})
					}
				}
			}

			bw := float64(maxX - minX + 1)
			bh := float64(maxY - minY + 1)
			if bw < 3 || bh < 3 || pixCount < 6 {
				continue
			}

			// 计算候选框内平均响应分数（box_score），低于 box_thresh 的噪点直接丢弃
			boxScore := probSum / float64(pixCount)
			if boxScore < ppocrDetBoxThresh {
				continue
			}

			// DBNet Unclip 外扩公式：d = area * unclip_ratio / perimeter
			// 对水平文本行精准补偿收缩核（shrink box）到真实文字外缘
			area := bw * bh
			perimeter := 2.0 * (bw + bh)
			expand := (area * ppocrDetUnclipRatio) / perimeter
			// 水平文本行左右适度外扩，既保证首尾字符不被裁切又防止吞入左侧 UI 图标
			expandX := expand * 0.72
			expandY := expand * 0.95

			x1 := int(math.Floor((float64(minX) - expandX) * ratioX))
			y1 := int(math.Floor((float64(minY) - expandY) * ratioY))
			x2 := int(math.Ceil((float64(maxX+1) + expandX) * ratioX))
			y2 := int(math.Ceil((float64(maxY+1) + expandY) * ratioY))

			if x1 < 0 {
				x1 = 0
			}
			if y1 < 0 {
				y1 = 0
			}
			if x2 > origW {
				x2 = origW
			}
			if y2 > origH {
				y2 = origH
			}
			if x2-x1 < 4 || y2-y1 < 4 {
				continue
			}
			boxes = append(boxes, image.Rect(x1, y1, x2, y2))
			if len(boxes) >= 3000 {
				break
			}
		}
	}

	// 按从上到下、从左到右预排序
	sort.Slice(boxes, func(i, j int) bool {
		if math.Abs(float64(boxes[i].Min.Y-boxes[j].Min.Y)) > float64(min(boxes[i].Dy(), boxes[j].Dy()))*0.5 {
			return boxes[i].Min.Y < boxes[j].Min.Y
		}
		return boxes[i].Min.X < boxes[j].Min.X
	})
	return boxes
}

// recognizeCropLocked 裁剪单个文本框并执行 PP-OCRv6 Rec 模型推理与 CTC 解码。
func (e *PPOCRv6Engine) recognizeCropLocked(src *image.RGBA, box image.Rectangle) (string, float64, error) {
	crop := cropRGBA(src, box)
	cw := crop.Bounds().Dx()
	ch := crop.Bounds().Dy()
	if cw <= 0 || ch <= 0 {
		return "", 0, nil
	}

	// 等比缩放到固定高度 48px，宽度动态计算
	targetH := ppocrRecImgHeight
	targetW := int(math.Ceil(float64(cw) * float64(targetH) / float64(ch)))
	if targetW < 16 {
		targetW = 16
	}
	if targetW > ppocrRecMaxWidth {
		targetW = ppocrRecMaxWidth
	}

	resized := resizeRGBA(crop, targetW, targetH)

	// Rec 归一化：BGR 顺序，(pixel/255.0 - 0.5) / 0.5 -> [-1.0, 1.0]
	planeSize := targetW * targetH
	input := make([]float32, 3*planeSize)
	for y := 0; y < targetH; y++ {
		rowOff := y * resized.Stride
		dstOff := y * targetW
		for x := 0; x < targetW; x++ {
			p := rowOff + x*4
			r := (float32(resized.Pix[p])/255.0 - 0.5) / 0.5
			g := (float32(resized.Pix[p+1])/255.0 - 0.5) / 0.5
			b := (float32(resized.Pix[p+2])/255.0 - 0.5) / 0.5
			idx := dstOff + x
			input[idx] = b
			input[planeSize+idx] = g
			input[2*planeSize+idx] = r
		}
	}

	outData, outDims, err := e.recSess.RunFloat32(input, []int64{1, 3, int64(targetH), int64(targetW)})
	if err != nil {
		return "", 0, fmt.Errorf("Rec 识别推理失败: %w", err)
	}
	if len(outDims) < 3 {
		return "", 0, fmt.Errorf("异常的 Rec 输出维度: %v", outDims)
	}
	timeSteps := int(outDims[1])
	vocabSize := int(outDims[2])
	if timeSteps <= 0 || vocabSize <= 0 || len(outData) < timeSteps*vocabSize {
		return "", 0, nil
	}

	text, score := ctcGreedyDecode(outData, timeSteps, vocabSize, e.dict)
	return text, score, nil
}

// ctcGreedyDecode 实现标准 PaddleOCR CTCLabelDecode 贪心解码：
// 索引 0 为 blank 空白符；索引 1..len(dict) 映射字典字符；若输出维度多 1 位则末尾为空格字符。
func ctcGreedyDecode(logits []float32, timeSteps, vocabSize int, dict []string) (string, float64) {
	var sb strings.Builder
	var scoreSum float64
	charCount := 0
	prevIdx := -1
	hasTrailingSpace := vocabSize == len(dict)+2

	for t := 0; t < timeSteps; t++ {
		row := logits[t*vocabSize : (t+1)*vocabSize]
		bestIdx := 0
		bestVal := row[0]
		minVal := row[0]
		for c := 1; c < vocabSize; c++ {
			v := row[c]
			if v > bestVal {
				bestVal = v
				bestIdx = c
			}
			if v < minVal {
				minVal = v
			}
		}

		// 去重连续相同索引，并跳过 CTC blank（索引 0）
		if bestIdx == 0 || bestIdx == prevIdx {
			prevIdx = bestIdx
			continue
		}
		prevIdx = bestIdx

		// 若模型输出的是原始 logits（未过 softmax），将其转换为概率置信度
		prob := float64(bestVal)
		if bestVal > 1.001 || minVal < -0.001 {
			var expSum float64
			for c := 0; c < vocabSize; c++ {
				expSum += math.Exp(float64(row[c] - bestVal))
			}
			if expSum > 0 {
				prob = 1.0 / expSum
			}
		}

		dictIdx := bestIdx - 1
		if dictIdx >= 0 && dictIdx < len(dict) {
			sb.WriteString(dict[dictIdx])
			scoreSum += prob
			charCount++
		} else if hasTrailingSpace && bestIdx == len(dict)+1 {
			sb.WriteByte(' ')
			scoreSum += prob
			charCount++
		}
	}

	if charCount == 0 {
		return "", 0
	}
	return strings.TrimSpace(sb.String()), scoreSum / float64(charCount)
}

// loadPPOCRv6Dict 支持直接读取纯文本字典（每行一个字符）或官方 rec inference.yml 中的 character_dict。
func loadPPOCRv6Dict(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")

	// 兼容直接解析官方 PaddleOCR inference.yml 的 character_dict 列表
	if strings.HasSuffix(strings.ToLower(path), ".yml") || strings.HasSuffix(strings.ToLower(path), ".yaml") {
		idx := strings.Index(text, "character_dict:")
		if idx < 0 {
			return nil, errors.New("inference.yml 中未找到 character_dict")
		}
		lines := strings.Split(text[idx:], "\n")
		out := make([]string, 0, len(lines))
		for _, rawLine := range lines[1:] {
			line := strings.TrimRight(rawLine, "\r")
			if !strings.HasPrefix(line, "  - ") {
				break
			}
			val := line[4:]
			if len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'' {
				val = strings.ReplaceAll(val[1:len(val)-1], "''", "'")
			} else if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
				val = strings.ReplaceAll(val[1:len(val)-1], `\"`, `"`)
				val = strings.ReplaceAll(val, `\\`, `\`)
			}
			out = append(out, val)
		}
		return out, nil
	}

	// 纯文本 dict.txt：每行一个字符（保留空格字符行）
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out, nil
}

func padImageWithBackground(img image.Image, pad int) *image.RGBA {
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w+pad*2, h+pad*2))
	bg := sampleImageCornerColor(img)
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	draw.Draw(dst, image.Rect(pad, pad, pad+w, pad+h), img, b.Min, draw.Src)
	return dst
}

func resizeRGBA(src image.Image, dstW, dstH int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}

func cropRGBA(src *image.RGBA, box image.Rectangle) *image.RGBA {
	clipped := box.Intersect(src.Bounds())
	if clipped.Empty() {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	dst := image.NewRGBA(image.Rect(0, 0, clipped.Dx(), clipped.Dy()))
	draw.Draw(dst, dst.Bounds(), src, clipped.Min, draw.Src)
	return dst
}

// makeSampleBGRAForTest 辅助测试（供单元测试校验颜色格式），保持编译无未使用导入。
var _ = color.RGBA{}

func firstExistingFile(dir string, names ...string) string {
	for _, n := range names {
		if n == "" {
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil && !st.IsDir() {
			return n
		}
	}
	return ""
}
