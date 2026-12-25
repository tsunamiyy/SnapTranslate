//go:build windows

package ocr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// RapidOCRReleaseURL 为 hiroi-sora 官方发布的 RapidOCR-json v0.2.0 Windows x64 离线包地址（内置 ONNX + PP-OCRv4）
	RapidOCRReleaseURL = "https://github.com/hiroi-sora/RapidOCR-json/releases/download/v0.2.0/RapidOCR-json_v0.2.0.7z"
)

// RapidStatus 用于向前端设置页汇报 RapidOCR-json 引擎的安装状态与可用模型列表。
type RapidStatus struct {
	Installed   bool     `json:"installed"`
	ExePath     string   `json:"exePath"`
	Dir         string   `json:"dir"`
	ModelsDir   string   `json:"modelsDir"`
	ActiveModel string   `json:"activeModel"`
	Models      []string `json:"models"`
	Message     string   `json:"message"`
}

// RapidInstallProgress 用于向前端实时推送一键下载与解压进度。
type RapidInstallProgress struct {
	Stage      string  `json:"stage"` // "downloading"下载中 / "extracting"解压中 / "done"完成 / "error"失败
	Percent    float64 `json:"percent"`
	Downloaded int64   `json:"downloaded"`
	Total      int64   `json:"total"`
	Message    string  `json:"message"`
}

// rapidModelSpec 描述一套完整的 PP-OCR 三段式 ONNX 模型组合（检测 det + 方向 cls + 识别 rec + 字典 keys）。
type rapidModelSpec struct {
	Key   string // 模型预设标识（如 ch-v4、en、ja）
	Label string // 前端展示名称
	Det   string // 文本检测模型（DBNet，负责定位文字四点坐标框）
	Cls   string // 文字方向分类模型（负责检测 180° 倒置文字）
	Rec   string // 文本识别模型（SVTR/CRNN，负责把裁剪出的文字行转为字符索引）
	Keys  string // 字符字典表（将模型输出索引映射为具体汉字/字母）
}

// rapidRequest 为写入 RapidOCR-json.exe 标准输入（stdin）的 JSON 请求结构。
type rapidRequest struct {
	ImageBase64 string `json:"image_base64"` // 传入 PNG/JPG 原始字节的 Base64，无需落盘临时文件
}

// rapidResponse 为从 RapidOCR-json.exe 标准输出（stdout）读取的 JSON 响应结构。
type rapidResponse struct {
	Code int             `json:"code"` // 100=识别成功，101=图片无文字，其余=错误码
	Data json.RawMessage `json:"data"` // 成功时为 []rapidBoxItem，失败或无字时为错误说明字符串
}

// rapidBoxItem 对应单个检测到的文本行：四点顺时针坐标框 + 置信度 + 识别文本。
type rapidBoxItem struct {
	Box   [4][2]float64 `json:"box"`   // [左上, 右上, 右下, 左下] 四个顶点坐标
	Score float64       `json:"score"` // 识别置信度（0~1）
	Text  string        `json:"text"`  // 识别出的文本内容
}

// RapidEngine 负责在后台常驻托管隐藏运行的 RapidOCR-json.exe 进程，
// 通过 stdin/stdout JSON 行协议复用已加载到内存的 ONNX 模型，避免每次截图重复冷启动。
type RapidEngine struct {
	mu           sync.Mutex     // 串行化管道读写，防止并发截图交错读取 stdout
	cmd          *exec.Cmd      // 当前常驻的 RapidOCR-json.exe 子进程
	stdin        io.WriteCloser // 子进程标准输入管道（发送 Base64 JSON）
	stdout       *bufio.Scanner // 子进程标准输出扫描器（逐行读取识别结果 JSON）
	activeExe    string         // 当前运行的可执行文件路径（变更时自动重启进程）
	activeModel  string         // 当前加载的模型预设 Key（切换语种时自动重启进程）
	activeModels string         // 当前加载的 models 目录路径
	closed       bool
}

// NewRapidEngine 创建懒加载的 RapidOCR-json 引擎管理器（首次识别时才真正拉起子进程）。
func NewRapidEngine() *RapidEngine {
	return &RapidEngine{}
}

// DefaultRapidOCRDir 返回程序默认托管的引擎存放目录（%AppData%\SnapTranslate\engines\RapidOCR-json）。
func DefaultRapidOCRDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "SnapTranslate", "engines", "RapidOCR-json")
}

// LocateRapidOCRExe 按优先级自动探测 RapidOCR-json.exe 与对应的 models 目录：
// 1. 用户在设置中指定的目录；2. 主程序同级目录；3. %AppData% 默认托管目录。
func LocateRapidOCRExe(configuredDir string) (exePath, dir, modelsDir string) {
	candidates := make([]string, 0, 8)
	if strings.TrimSpace(configuredDir) != "" {
		candidates = append(candidates, strings.TrimSpace(configuredDir))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "RapidOCR-json"),
			filepath.Join(exeDir, "engines", "RapidOCR-json"),
		)
	}
	candidates = append(candidates, DefaultRapidOCRDir())

	for _, root := range candidates {
		if foundExe := findExeInDir(root); foundExe != "" {
			d := filepath.Dir(foundExe)
			m := filepath.Join(d, "models")
			return foundExe, d, m
		}
	}
	return "", "", ""
}

func findExeInDir(root string) string {
	if root == "" {
		return ""
	}
	info, err := os.Stat(root)
	if err != nil {
		return ""
	}
	if !info.IsDir() {
		if strings.EqualFold(filepath.Base(root), "RapidOCR-json.exe") {
			return root
		}
		return ""
	}
	direct := filepath.Join(root, "RapidOCR-json.exe")
	if st, err := os.Stat(direct); err == nil && !st.IsDir() {
		return direct
	}
	// 向下探测一层子目录（例如解压官方 7z 包后自动生成的 RapidOCR-json_v0.2.0\RapidOCR-json.exe）
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		nested := filepath.Join(root, ent.Name(), "RapidOCR-json.exe")
		if st, err := os.Stat(nested); err == nil && !st.IsDir() {
			return nested
		}
	}
	return ""
}

// InspectRapidStatus 检查本地是否已安装 RapidOCR-json 并扫描可用的 ONNX 模型预设。
func InspectRapidStatus(configuredDir, activeModel string) RapidStatus {
	exePath, dir, modelsDir := LocateRapidOCRExe(configuredDir)
	if exePath == "" {
		return RapidStatus{
			Installed:   false,
			Dir:         DefaultRapidOCRDir(),
			ActiveModel: normalizeRapidModelKey(activeModel),
			Message:     "未检测到 RapidOCR-json 离线引擎",
		}
	}

	available := listAvailableRapidModels(modelsDir)
	if len(available) == 0 {
		return RapidStatus{
			Installed:   false,
			ExePath:     exePath,
			Dir:         dir,
			ModelsDir:   modelsDir,
			ActiveModel: normalizeRapidModelKey(activeModel),
			Message:     "已找到 RapidOCR-json.exe，但缺少 models 模型文件",
		}
	}

	chosen := normalizeRapidModelKey(activeModel)
	spec, ok := resolveRapidModelSpec(modelsDir, chosen)
	if !ok {
		chosen = available[0]
		spec, _ = resolveRapidModelSpec(modelsDir, chosen)
	}

	return RapidStatus{
		Installed:   true,
		ExePath:     exePath,
		Dir:         dir,
		ModelsDir:   modelsDir,
		ActiveModel: chosen,
		Models:      available,
		Message:     fmt.Sprintf("已就绪 · %s", spec.Label),
	}
}

func normalizeRapidModelKey(key string) string {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "ch-v4", "zh", "zh-cn", "zh-hans", "auto", "":
		return "ch-v4"
	case "ch-v3":
		return "ch-v3"
	case "en", "en-us":
		return "en"
	case "cht", "zh-tw", "zh-hant":
		return "cht"
	case "ja", "ja-jp":
		return "ja"
	case "ko", "ko-kr":
		return "ko"
	case "ru", "ru-ru":
		return "ru"
	default:
		return "ch-v4"
	}
}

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

// resolveRapidModelSpec 根据语种预设在 models 目录中匹配对应的 det / cls / rec ONNX 模型与 keys 字典。
func resolveRapidModelSpec(modelsDir, key string) (rapidModelSpec, bool) {
	cls := firstExistingFile(modelsDir, "ch_ppocr_mobile_v2.0_cls_infer.onnx")
	detV4 := firstExistingFile(modelsDir, "ch_PP-OCRv4_det_infer.onnx", "ch_PP-OCRv3_det_infer.onnx")
	detV3 := firstExistingFile(modelsDir, "ch_PP-OCRv3_det_infer.onnx", "ch_PP-OCRv4_det_infer.onnx")

	switch normalizeRapidModelKey(key) {
	case "ch-v4":
		rec := firstExistingFile(modelsDir, "ch_PP-OCRv4_rec_infer.onnx", "ch_PP-OCRv3_rec_infer.onnx")
		keys := firstExistingFile(modelsDir, "ppocr_keys_v1.txt")
		if detV4 != "" && rec != "" && keys != "" {
			label := "简体中文/英文 (PP-OCRv4)"
			if strings.Contains(rec, "v3") {
				label = "简体中文/英文 (PP-OCRv3)"
			}
			return rapidModelSpec{Key: "ch-v4", Label: label, Det: detV4, Cls: cls, Rec: rec, Keys: keys}, true
		}
	case "ch-v3":
		rec := firstExistingFile(modelsDir, "ch_PP-OCRv3_rec_infer.onnx")
		keys := firstExistingFile(modelsDir, "ppocr_keys_v1.txt")
		if detV3 != "" && rec != "" && keys != "" {
			return rapidModelSpec{Key: "ch-v3", Label: "简体中文/英文 (PP-OCRv3)", Det: detV3, Cls: cls, Rec: rec, Keys: keys}, true
		}
	case "en":
		det := firstExistingFile(modelsDir, "en_PP-OCRv3_det_infer.onnx", detV4)
		rec := firstExistingFile(modelsDir, "en_PP-OCRv4_rec_infer.onnx", "en_PP-OCRv3_rec_infer.onnx")
		keys := firstExistingFile(modelsDir, "en_dict.txt", "dict_en.txt")
		if det != "" && rec != "" && keys != "" {
			return rapidModelSpec{Key: "en", Label: "English (PP-OCR)", Det: det, Cls: cls, Rec: rec, Keys: keys}, true
		}
	case "cht":
		rec := firstExistingFile(modelsDir, "chinese_cht_PP-OCRv3_rec_infer.onnx", "ch_PP-OCRv4_rec_infer.onnx")
		keys := firstExistingFile(modelsDir, "chinese_cht_dict.txt", "dict_chinese_cht.txt", "ppocr_keys_v1.txt")
		if detV4 != "" && rec != "" && keys != "" {
			return rapidModelSpec{Key: "cht", Label: "繁體中文 (PP-OCR)", Det: detV4, Cls: cls, Rec: rec, Keys: keys}, true
		}
	case "ja":
		rec := firstExistingFile(modelsDir, "japan_PP-OCRv3_rec_infer.onnx")
		keys := firstExistingFile(modelsDir, "japan_dict.txt", "dict_japan.txt")
		if detV4 != "" && rec != "" && keys != "" {
			return rapidModelSpec{Key: "ja", Label: "日本語 (PP-OCR)", Det: detV4, Cls: cls, Rec: rec, Keys: keys}, true
		}
	case "ko":
		rec := firstExistingFile(modelsDir, "korean_PP-OCRv3_rec_infer.onnx")
		keys := firstExistingFile(modelsDir, "korean_dict.txt", "dict_korean.txt")
		if detV4 != "" && rec != "" && keys != "" {
			return rapidModelSpec{Key: "ko", Label: "한국어 (PP-OCR)", Det: detV4, Cls: cls, Rec: rec, Keys: keys}, true
		}
	case "ru":
		rec := firstExistingFile(modelsDir, "cyrillic_PP-OCRv3_rec_infer.onnx")
		keys := firstExistingFile(modelsDir, "cyrillic_dict.txt", "dict_cyrillic.txt")
		if detV4 != "" && rec != "" && keys != "" {
			return rapidModelSpec{Key: "ru", Label: "Русский (PP-OCR)", Det: detV4, Cls: cls, Rec: rec, Keys: keys}, true
		}
	}

	// 兜底策略：若请求的语种模型缺失，自动回退到默认的 ch-v4 中英通用模型
	if key != "ch-v4" {
		return resolveRapidModelSpec(modelsDir, "ch-v4")
	}
	return rapidModelSpec{}, false
}

func listAvailableRapidModels(modelsDir string) []string {
	order := []string{"ch-v4", "en", "cht", "ja", "ko", "ru", "ch-v3"}
	seen := make(map[string]bool)
	out := make([]string, 0, len(order))
	for _, k := range order {
		if spec, ok := resolveRapidModelSpec(modelsDir, k); ok && spec.Key == k && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// Close 在应用退出时关闭后台常驻的 RapidOCR-json.exe 进程，释放内存。
func (r *RapidEngine) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.stopWorkerLocked()
}

func (r *RapidEngine) stopWorkerLocked() {
	if r.stdin != nil {
		_ = r.stdin.Close()
		r.stdin = nil
	}
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
		_ = r.cmd.Wait()
	}
	r.cmd = nil
	r.stdout = nil
	r.activeExe = ""
	r.activeModel = ""
	r.activeModels = ""
}

// ensureWorkerLocked 确保后台 RapidOCR-json.exe 已按目标模型参数启动并完成 ONNX 模型加载。
func (r *RapidEngine) ensureWorkerLocked(exePath, modelsDir string, spec rapidModelSpec) error {
	if r.cmd != nil && r.cmd.Process != nil &&
		r.activeExe == exePath && r.activeModels == modelsDir && r.activeModel == spec.Key {
		return nil
	}
	r.stopWorkerLocked()

	// 通过命令行参数向 RapidOCR-json 指定 ONNX 模型与推理超参数：
	// --ensureAscii=1 强制 ASCII 转义输出，防止 Windows 控制台编码导致中文乱码；
	// --padding=50 给图片四周补 50px 白边，显著提升贴边小字检测率；
	// --maxSideLen=1280 限制长边缩放尺寸，平衡高清大图识别速度与小字清晰度。
	args := []string{
		"--ensureAscii=1",
		"--models=" + modelsDir,
		"--det=" + spec.Det,
		"--rec=" + spec.Rec,
		"--keys=" + spec.Keys,
		"--numThread=4",
		"--padding=50",
		"--maxSideLen=1280",
		"--doAngle=0",
		"--mostAngle=0",
	}
	if spec.Cls != "" {
		args = append(args, "--cls="+spec.Cls)
	}

	cmd := exec.Command(exePath, args...)
	cmd.Dir = filepath.Dir(exePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW：静默后台运行，绝不闪现黑框
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("打开 RapidOCR stdin 失败: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("打开 RapidOCR stdout 失败: %w", err)
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 RapidOCR-json.exe 失败: %w", err)
	}

	scanner := bufio.NewScanner(stdoutPipe)
	scanner.Buffer(make([]byte, 256*1024), 16*1024*1024)

	// 阻塞等待 RapidOCR-json 加载完 ONNX 模型并打印就绪信号 "OCR init completed."（超时 15 秒）
	initCh := make(chan error, 1)
	go func() {
		for scanner.Scan() {
			line := scanner.Text()
			if strings.Contains(line, "OCR init completed.") {
				initCh <- nil
				return
			}
		}
		if err := scanner.Err(); err != nil {
			initCh <- err
			return
		}
		initCh <- errors.New("RapidOCR-json 进程在初始化完成前意外退出")
	}()

	select {
	case err := <-initCh:
		if err != nil {
			_ = stdin.Close()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return fmt.Errorf("RapidOCR 初始化失败: %w", err)
		}
	case <-time.After(15 * time.Second):
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return errors.New("RapidOCR-json 初始化超时（15s）")
	}

	r.cmd = cmd
	r.stdin = stdin
	r.stdout = scanner
	r.activeExe = exePath
	r.activeModel = spec.Key
	r.activeModels = modelsDir
	return nil
}

// RecognizePNG 调用常驻 RapidOCR-json（ONNX + PP-OCRv4）对 PNG 字节执行离线识别，
// 再经过 Umi-OCR tbpu 算法完成同行/自然段合并与边界取色，输出可直接用于原位覆写的 Result。
func (r *RapidEngine) RecognizePNG(
	ctx context.Context,
	pngBytes []byte,
	configuredDir string,
	modelKey string,
	mergeParagraphs bool,
) (*Result, error) {
	if len(pngBytes) == 0 {
		return nil, errors.New("empty image data")
	}
	exePath, _, modelsDir := LocateRapidOCRExe(configuredDir)
	if exePath == "" {
		return nil, errors.New("未安装 RapidOCR-json 离线引擎，请在「设置 → OCR 识别引擎」中一键下载或选择本地目录")
	}
	spec, ok := resolveRapidModelSpec(modelsDir, modelKey)
	if !ok {
		return nil, errors.New("RapidOCR-json 目录下缺少 models 模型文件")
	}

	img, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("解码图片失败: %w", err)
	}
	origW := img.Bounds().Dx()
	origH := img.Bounds().Dy()

	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	resp, err := r.callWorker(ctx, exePath, modelsDir, spec, b64)
	if err != nil {
		return nil, err
	}

	if resp.Code == 101 {
		return &Result{
			Text:        "",
			Blocks:      nil,
			ImageWidth:  origW,
			ImageHeight: origH,
			Language:    spec.Label,
		}, nil
	}
	if resp.Code != 100 {
		var errMsg string
		_ = json.Unmarshal(resp.Data, &errMsg)
		if errMsg == "" {
			errMsg = string(resp.Data)
		}
		return nil, fmt.Errorf("RapidOCR 识别错误 (code=%d): %s", resp.Code, errMsg)
	}

	var items []rapidBoxItem
	if err := json.Unmarshal(resp.Data, &items); err != nil {
		return nil, fmt.Errorf("解析 RapidOCR 识别结果失败: %w", err)
	}

	rawBlocks := make([]TextBlock, 0, len(items))
	for _, it := range items {
		txt := cleanOCRText(it.Text)
		if txt == "" || it.Score < 0.35 {
			continue
		}
		minX := math.Min(math.Min(it.Box[0][0], it.Box[1][0]), math.Min(it.Box[2][0], it.Box[3][0]))
		minY := math.Min(math.Min(it.Box[0][1], it.Box[1][1]), math.Min(it.Box[2][1], it.Box[3][1]))
		maxX := math.Max(math.Max(it.Box[0][0], it.Box[1][0]), math.Max(it.Box[2][0], it.Box[3][0]))
		maxY := math.Max(math.Max(it.Box[0][1], it.Box[1][1]), math.Max(it.Box[2][1], it.Box[3][1]))

		x := math.Max(0, minX)
		y := math.Max(0, minY)
		w := math.Min(float64(origW)-x, maxX-x)
		h := math.Min(float64(origH)-y, maxY-y)
		if w < 2 || h < 2 {
			continue
		}
		// 过滤 22×22 以内疑似 UI 小图标误识别产生的单字符噪点
		if w <= 22 && h <= 22 && len([]rune(txt)) <= 2 && isIconNoise(txt) {
			continue
		}

		rawBlocks = append(rawBlocks, TextBlock{
			Text:      txt,
			X:         x,
			Y:         y,
			Width:     w,
			Height:    h,
			LineCount: 1,
		})
	}

	// 执行移植自 Umi-OCR 的 tbpu 同行/自然段合并算法，并对合并后的文本框重采样背景/前景色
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
		Language:    spec.Label,
	}, nil
}

// callWorker 通过 stdin/stdout JSON 管道向常驻进程发送一次识别请求；
// 若子进程意外崩溃，自动重启并重试一次。
func (r *RapidEngine) callWorker(
	ctx context.Context,
	exePath, modelsDir string,
	spec rapidModelSpec,
	imageB64 string,
) (*rapidResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil, errors.New("RapidOCR engine closed")
	}

	for attempt := 0; attempt < 2; attempt++ {
		if err := r.ensureWorkerLocked(exePath, modelsDir, spec); err != nil {
			return nil, err
		}

		payload, err := json.Marshal(rapidRequest{ImageBase64: imageB64})
		if err != nil {
			return nil, err
		}
		if _, err := r.stdin.Write(append(payload, '\n')); err != nil {
			r.stopWorkerLocked()
			continue
		}

		type scanResult struct {
			line string
			ok   bool
		}
		ch := make(chan scanResult, 1)
		go func(sc *bufio.Scanner) {
			for sc.Scan() {
				txt := strings.TrimSpace(sc.Text())
				if strings.HasPrefix(txt, "{") {
					ch <- scanResult{line: txt, ok: true}
					return
				}
			}
			ch <- scanResult{ok: false}
		}(r.stdout)

		select {
		case <-ctx.Done():
			r.stopWorkerLocked()
			return nil, ctx.Err()
		case sr := <-ch:
			if !sr.ok {
				r.stopWorkerLocked()
				continue
			}
			var resp rapidResponse
			if err := json.Unmarshal([]byte(sr.line), &resp); err != nil {
				return nil, fmt.Errorf("解析 RapidOCR JSON 响应失败: %w", err)
			}
			return &resp, nil
		}
	}
	return nil, errors.New("RapidOCR-json 进程无响应，请重试")
}

// DownloadAndInstallRapidOCR 从 GitHub 下载官方 RapidOCR-json v0.2.0 压缩包，
// 并调用 Windows 内置 bsdtar（tar.exe，原生支持 .7z）自动解压到目标目录。
func DownloadAndInstallRapidOCR(
	ctx context.Context,
	destDir string,
	onProgress func(RapidInstallProgress),
) (RapidStatus, error) {
	if strings.TrimSpace(destDir) == "" {
		destDir = DefaultRapidOCRDir()
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return RapidStatus{}, fmt.Errorf("创建引擎目录失败: %w", err)
	}

	report := func(p RapidInstallProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}

	archivePath := filepath.Join(destDir, "RapidOCR-json_v0.2.0.7z.tmp")
	defer os.Remove(archivePath)

	report(RapidInstallProgress{
		Stage:   "downloading",
		Percent: 0,
		Message: "正在连接 GitHub 下载 RapidOCR-json v0.2.0 (PP-OCRv4)…",
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, RapidOCRReleaseURL, nil)
	if err != nil {
		return RapidStatus{}, err
	}
	req.Header.Set("User-Agent", "SnapTranslate/1.1")

	client := &http.Client{Timeout: 0} // 下载超时由外部 ctx 控制
	resp, err := client.Do(req)
	if err != nil {
		return RapidStatus{}, fmt.Errorf("下载 RapidOCR-json 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return RapidStatus{}, fmt.Errorf("下载失败 (HTTP %d)", resp.StatusCode)
	}

	outFile, err := os.Create(archivePath)
	if err != nil {
		return RapidStatus{}, fmt.Errorf("创建临时文件失败: %w", err)
	}

	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 64*1024)
	lastEmit := time.Now()

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := outFile.Write(buf[:n]); wErr != nil {
				_ = outFile.Close()
				return RapidStatus{}, fmt.Errorf("写入下载文件失败: %w", wErr)
			}
			downloaded += int64(n)
			if time.Since(lastEmit) >= 180*time.Millisecond {
				pct := 0.0
				if total > 0 {
					pct = math.Min(90, float64(downloaded)/float64(total)*90)
				}
				report(RapidInstallProgress{
					Stage:      "downloading",
					Percent:    math.Round(pct*10) / 10,
					Downloaded: downloaded,
					Total:      total,
					Message: fmt.Sprintf(
						"正在下载离线引擎… %.1f / %.1f MB",
						float64(downloaded)/1024/1024,
						float64(max(total, downloaded))/1024/1024,
					),
				})
				lastEmit = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = outFile.Close()
			return RapidStatus{}, fmt.Errorf("下载中断: %w", readErr)
		}
	}
	if err := outFile.Close(); err != nil {
		return RapidStatus{}, err
	}

	report(RapidInstallProgress{
		Stage:      "extracting",
		Percent:    92,
		Downloaded: downloaded,
		Total:      total,
		Message:    "下载完成，正在解压 PP-OCRv4 模型文件…",
	})

	cmd := exec.CommandContext(ctx, "tar.exe", "-xf", archivePath, "-C", destDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return RapidStatus{}, fmt.Errorf("解压 RapidOCR-json 失败（请确保 Windows tar.exe 可用）: %v %s", err, strings.TrimSpace(string(out)))
	}

	status := InspectRapidStatus(destDir, "ch-v4")
	if !status.Installed {
		return status, errors.New("解压后未找到 RapidOCR-json.exe 或 models 目录")
	}

	report(RapidInstallProgress{
		Stage:      "done",
		Percent:    100,
		Downloaded: downloaded,
		Total:      total,
		Message:    "RapidOCR-json (PP-OCRv4) 安装完成！",
	})
	return status, nil
}
