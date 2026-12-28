//go:build windows

package ocr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPPOCRv6DictAndCTCDecode(t *testing.T) {
	dict := []string{"H", "i", "你", "好"}
	// 模拟 6 个时间步，vocabSize = len(dict)+2（0=blank，1..4=dict，5=space）
	vocab := len(dict) + 2
	// 序列索引: [1('H'), 1('H'), 0(blank), 2('i'), 5(' '), 3('你'), 4('好')]
	seq := []int{1, 1, 0, 2, 5, 3, 4}
	logits := make([]float32, len(seq)*vocab)
	for step, idx := range seq {
		logits[step*vocab+idx] = 0.96
	}
	got, score := ctcGreedyDecode(logits, len(seq), vocab, dict)
	if got != "Hi 你好" {
		t.Fatalf("CTC 解码不符: got=%q, want=%q", got, "Hi 你好")
	}
	if score < 0.9 {
		t.Fatalf("置信度异常: %v", score)
	}
}

func TestPPOCRv6DBPostProcess(t *testing.T) {
	// 构造 200x100 概率图，在 (40..140, 30..50) 处放置高概率水平文本区域
	w, h := 200, 100
	prob := make([]float32, w*h)
	for y := 30; y < 50; y++ {
		for x := 40; x < 140; x++ {
			prob[y*w+x] = 0.92
		}
	}
	boxes := dbPostProcess(prob, w, h, 400, 200)
	if len(boxes) != 1 {
		t.Fatalf("期望检测到 1 个文本框，实际 %d 个: %+v", len(boxes), boxes)
	}
	b := boxes[0]
	if b.Dx() < 180 || b.Dy() < 36 {
		t.Fatalf("Unclip 还原尺寸偏小: %+v", b)
	}
}

func TestPPOCRv6LoadOfficialYmlDict(t *testing.T) {
	ymlPath := filepath.Join("..", "..", "vendor-cache", "ppocrv6", "rec_inference.yml")
	if _, err := os.Stat(ymlPath); err != nil {
		t.Skip("本地未缓存 rec_inference.yml，跳过字典解析测试")
	}
	dict, err := loadPPOCRv6Dict(ymlPath)
	if err != nil {
		t.Fatalf("解析官方 PP-OCRv6 inference.yml 失败: %v", err)
	}
	if len(dict) < 15000 {
		t.Fatalf("PP-OCRv6 字典字符数过少: %d", len(dict))
	}
	t.Logf("成功解析官方 PP-OCRv6 字典: %d 个字符", len(dict))
}

func TestPPOCRv6LiveInference(t *testing.T) {
	dir := filepath.Join("..", "..", "vendor-cache", "ppocrv6")
	st := InspectPPOCRv6Status(dir)
	if !st.Installed {
		t.Skipf("跳过真机推理测试（尚未放入完整 PP-OCRv6 资产: %s）", st.Message)
	}

	tmpImg := filepath.Join(t.TempDir(), "ppocrv6_live.png")
	ps := `$ErrorActionPreference = "Stop"
Add-Type -AssemblyName System.Drawing
$bmp = New-Object System.Drawing.Bitmap 720, 200
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAlias
$g.Clear([System.Drawing.Color]::White)
$font = New-Object System.Drawing.Font("Microsoft YaHei", [float]22)
$g.DrawString("SnapTranslate PP-OCRv6 离线识字测试", $font, [System.Drawing.Brushes]::Black, 24, 34)
$g.DrawString("func main() { fmt.Println(2026) }", $font, [System.Drawing.Brushes]::Black, 24, 108)
$g.Dispose()
$bmp.Save("` + tmpImg + `", [System.Drawing.Imaging.ImageFormat]::Png)
$bmp.Dispose()`
	if out, err := exec.Command("powershell", "-NoProfile", "-Command", ps).CombinedOutput(); err != nil {
		t.Fatalf("生成测试图失败: %v %s", err, string(out))
	}
	raw, err := os.ReadFile(tmpImg)
	if err != nil {
		t.Fatal(err)
	}

	eng := NewPPOCRv6Engine()
	defer eng.Close()

	res, err := eng.RecognizePNG(context.Background(), raw, dir, false)
	if err != nil {
		t.Fatalf("PP-OCRv6 实测推理失败: %v", err)
	}
	t.Logf("PP-OCRv6 实测输出 (%s, blocks=%d):\n%s", res.Language, len(res.Blocks), res.Text)
	if !strings.Contains(res.Text, "SnapTranslate") || !strings.Contains(res.Text, "离线识字") {
		t.Fatalf("PP-OCRv6 识别结果不达标: %q", res.Text)
	}

	// 实测热缓存二次推理耗时（模型已常驻内存）
	t0 := time.Now()
	res2, err := eng.RecognizePNG(context.Background(), raw, dir, false)
	if err != nil {
		t.Fatalf("热缓存二次推理失败: %v", err)
	}
	t.Logf("热缓存二次推理耗时: %dms (blocks=%d)", time.Since(t0).Milliseconds(), len(res2.Blocks))

	// 测试多行英文长段 + 中文 + 日文 + 符号混排 + tbpu 自然段合并
	multiImg := filepath.Join(t.TempDir(), "ppocrv6_multi.png")
	psMulti := `$ErrorActionPreference = "Stop"
Add-Type -AssemblyName System.Drawing
$bmp = New-Object System.Drawing.Bitmap 760, 280
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAlias
$g.Clear([System.Drawing.Color]::White)
$f = New-Object System.Drawing.Font("Microsoft YaHei", [float]16)
$g.DrawString("In a Retrieval-Augmented Generation pipeline, long text", $f, [System.Drawing.Brushes]::Black, 20, 20)
$g.DrawString("is split into chunks so each chunk fits easily into context.", $f, [System.Drawing.Brushes]::Black, 20, 48)
$g.DrawString("中文与 English 以及 日本語テスト 100% 精准识别。", $f, [System.Drawing.Brushes]::Black, 20, 120)
$g.DrawString("const ok = (a >= 10 && b !== null) ? true : false;", $f, [System.Drawing.Brushes]::Black, 20, 185)
$g.Dispose()
$bmp.Save("` + multiImg + `", [System.Drawing.Imaging.ImageFormat]::Png)
$bmp.Dispose()`
	if out, err := exec.Command("powershell", "-NoProfile", "-Command", psMulti).CombinedOutput(); err != nil {
		t.Fatalf("生成多语种测试图失败: %v %s", err, string(out))
	}
	rawMulti, _ := os.ReadFile(multiImg)
	t1 := time.Now()
	resMulti, err := eng.RecognizePNG(context.Background(), rawMulti, dir, true)
	if err != nil {
		t.Fatalf("多语种测试失败: %v", err)
	}
	t.Logf("多语种+tbpu 实测 (%dms, blocks=%d):\n%s", time.Since(t1).Milliseconds(), len(resMulti.Blocks), resMulti.Text)
	if !strings.Contains(resMulti.Text, "Retrieval-Augmented Generation") ||
		!strings.Contains(resMulti.Text, "const ok =") {
		t.Fatalf("多语种/代码识别结果不达标: %q", resMulti.Text)
	}
}
