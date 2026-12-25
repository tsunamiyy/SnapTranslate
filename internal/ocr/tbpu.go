package ocr

import (
	"image"
	"math"
	"sort"
	"strings"

	"snap-translate/internal/capture"
)

// tbpu（Text Block Processing Unit，文本块后处理单元）
// 移植自 Umi-OCR v2 的同行合并（merge_line.py）与自然段合并（merge_para.py）算法，
// 并针对桌面截图场景补充了短菜单项防误合并保护，以及合并后的背景/前景色重采样。

const (
	tbpuMllhX = 2.0 // 同行合并时的水平间距阈值系数（行高的倍数）
	tbpuMllhY = 0.5 // 同行合并时的垂直基线偏差阈值系数（行高的倍数）
	tbpuMllhH = 0.5 // 允许合并的行高差异阈值系数（行高的倍数）
)

type tbpuBlock struct {
	block      TextBlock
	lineHeight float64 // 单行高度（合并成多行段落后仍保留首行行高作为参照）
	deleted    bool    // 已被合并进前一个文块时标记为 true
}

// ProcessTextBlocks 对原始 OCR 识别出的零散文本框执行 Umi-OCR tbpu 后处理流水线：
//   - 阶段 1：始终执行同行水平合并（MergeLine）与从上到下、从左到右阅读顺序排序（SortLines）；
//   - 阶段 2：当 mergeParagraphs 为 true 时，额外执行同栏自然段合并（MergePara），
//     支持首行缩进 2 格判定以及汉藏/西文智能空格拼接。
func ProcessTextBlocks(raw []TextBlock, img image.Image, mergeParagraphs bool) []TextBlock {
	if len(raw) == 0 {
		return nil
	}

	items := make([]*tbpuBlock, 0, len(raw))
	for _, b := range raw {
		if strings.TrimSpace(b.Text) == "" || b.Width <= 0 || b.Height <= 0 {
			continue
		}
		b.LineCount = max(1, b.LineCount)
		items = append(items, &tbpuBlock{
			block:      b,
			lineHeight: b.Height / float64(b.LineCount),
		})
	}
	if len(items) == 0 {
		return nil
	}

	// 阶段 1：合并属于同一视觉横行的零散片段（MergeLine）
	lines := tbpuMergeLine(items)

	// 阶段 2：按需将同一栏内相邻横行合并为自然段（MergePara）
	var finalItems []*tbpuBlock
	if mergeParagraphs && len(lines) > 1 {
		finalItems = tbpuMergePara(lines)
	} else {
		tbpuSortLines(lines)
		finalItems = lines
	}

	out := make([]TextBlock, 0, len(finalItems))
	for _, it := range finalItems {
		b := it.block
		b.X = math.Round(b.X*10) / 10
		b.Y = math.Round(b.Y*10) / 10
		b.Width = math.Round(b.Width*10) / 10
		b.Height = math.Round(b.Height*10) / 10
		if img != nil {
			b.BgColor, b.FgColor = capture.SampleBoxColors(
				img,
				int(math.Round(b.X)),
				int(math.Round(b.Y)),
				int(math.Round(b.Width)),
				int(math.Round(b.Height)),
			)
		}
		out = append(out, b)
	}
	return out
}

// tbpuMergeLine 对应 Umi-OCR 的 MergeLine.mergeLine：
// 按左上角 X 坐标从小到大排序，将水平紧邻且垂直基线一致的文块合并为同一行。
func tbpuMergeLine(items []*tbpuBlock) []*tbpuBlock {
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].block.X < items[j].block.X
	})

	res := make([]*tbpuBlock, 0, len(items))
	for i := 0; i < len(items); i++ {
		a := items[i]
		if a.deleted {
			continue
		}
		for j := i + 1; j < len(items); j++ {
			b := items[j]
			if b.deleted {
				continue
			}
			if tbpuIsSameLine(a.block, b.block) {
				sep := tbpuSmartSeparator(a.block.Text, b.block.Text)
				tbpuMergeTwo(a, b, sep, false)
			}
		}
		res = append(res, a)
	}
	return res
}

func tbpuIsSameLine(a, b TextBlock) bool {
	axRight := a.X + a.Width
	ayTop := a.Y
	ah := a.Height
	bxLeft := b.X
	byTop := b.Y
	bh := b.Height

	lx := ah * tbpuMllhX
	ly := ah * tbpuMllhY
	lh := ah * tbpuMllhH

	return math.Abs(bxLeft-axRight) < lx &&
		math.Abs(byTop-ayTop) < ly &&
		math.Abs(bh-ah) < lh
}

// tbpuMergePara 对应 Umi-OCR 的 MergePara.mergePara：
// 按左上角 Y 坐标从上到下排序，将同一栏内满足行距与左对齐规则的连续行合并为自然段。
func tbpuMergePara(lines []*tbpuBlock) []*tbpuBlock {
	sort.SliceStable(lines, func(i, j int) bool {
		return lines[i].block.Y < lines[j].block.Y
	})

	for _, it := range lines {
		it.deleted = false
		it.lineHeight = it.block.Height
		it.block.LineCount = 1
	}

	res := make([]*tbpuBlock, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		a := lines[i]
		if a.deleted {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			b := lines[j]
			if b.deleted {
				continue
			}
			if tbpuIsSameColumn(a, b) {
				if tbpuIsSamePara(a, b) {
					sep := tbpuSmartSeparator(a.block.Text, b.block.Text)
					tbpuMergeTwo(a, b, sep, true)
				} else {
					// 同栏但已不属于同一段落（如遇到空行或换段），停止继续向下合并
					break
				}
			}
		}
		res = append(res, a)
	}

	tbpuSortLines(res)
	return res
}

// tbpuIsSameColumn 判断两个文块是否属于同一栏：行高相近且水平 X 投影存在重叠。
func tbpuIsSameColumn(a, b *tbpuBlock) bool {
	ah := a.lineHeight
	bh := b.block.Height
	if math.Abs(bh-ah) > ah*tbpuMllhH {
		return false
	}
	ax1, ax2 := a.block.X, a.block.X+a.block.Width
	bx1, bx2 := b.block.X, b.block.X+b.block.Width
	if ax2 < bx1 || ax1 > bx2 {
		return false
	}
	return true
}

// tbpuIsSamePara 判断同栏相邻两行是否属于同一自然段：
// 综合校验垂直行距、左边界对齐（支持中文首行缩进约 2 格），并保护短菜单项不被误合并。
func tbpuIsSamePara(a, b *tbpuBlock) bool {
	// 保护短单行 UI 菜单/侧边栏条目（如「关于」「外观」「快捷键」），
	// 防止竖排紧邻的短标签被错误拼成一个大段落。
	if a.block.LineCount == 1 && looksLikeShortMenuItem(a.block) && looksLikeShortMenuItem(b.block) {
		return false
	}

	lh := a.lineHeight
	// 垂直行距判定（在 Umi-OCR 阈值基础上略微放宽至 0.58 倍行高，适配现代网页 1.5 倍行距）
	ayBottom := a.block.Y + a.block.Height
	byTop := b.block.Y
	lyMax := lh * 0.58
	lyMin := lh * 0.25
	if byTop < ayBottom-lyMin || byTop > ayBottom+lyMax {
		return false
	}

	// 左边界对齐判定（移植自 Umi-OCR merge_para.py，首行允许向右缩进约 2 个汉字宽度）
	ah := lh * tbpuMllhH
	lx := ah * tbpuMllhX
	ax := a.block.X
	bx := b.block.X
	if a.block.LineCount == 1 {
		// 首行可比第二行偏右最多 2.5*ah + lx
		return ax-ah*2.5-lx <= bx && bx <= ax+lx
	}
	return math.Abs(ax-bx) <= lx
}

func looksLikeShortMenuItem(b TextBlock) bool {
	runes := []rune(strings.TrimSpace(b.Text))
	if len(runes) > 10 || b.Width > 170 {
		return false
	}
	for _, r := range runes {
		switch r {
		case ',', '.', ';', '!', '?', '，', '。', '；', '！', '？', '、':
			return false
		}
	}
	return true
}

func tbpuMergeTwo(a, b *tbpuBlock, sep string, incrementLine bool) {
	minX := math.Min(a.block.X, b.block.X)
	minY := math.Min(a.block.Y, b.block.Y)
	maxX := math.Max(a.block.X+a.block.Width, b.block.X+b.block.Width)
	maxY := math.Max(a.block.Y+a.block.Height, b.block.Y+b.block.Height)

	a.block.X = minX
	a.block.Y = minY
	a.block.Width = maxX - minX
	a.block.Height = maxY - minY
	a.block.Text = a.block.Text + sep + b.block.Text
	if incrementLine {
		a.block.LineCount++
	}
	b.deleted = true
}

// tbpuSortLines 对应 Umi-OCR 的 MergeLine.sortLines：
// 按阅读顺序排序——垂直投影不重叠时从上到下，垂直投影重叠（同一行多栏）时从左到右。
func tbpuSortLines(items []*tbpuBlock) {
	sort.SliceStable(items, func(i, j int) bool {
		a := items[i].block
		b := items[j].block
		ay1, ay2 := a.Y, a.Y+a.Height
		by1, by2 := b.Y, b.Y+b.Height
		if ay2 < by1 || ay1 > by2 {
			return ay1 < by1
		}
		return a.X < b.X
	})
}

// tbpuSmartSeparator 对应 Umi-OCR 的 merge2line 中西文智能拼接规则：
// 前一段末尾与后一段开头同属中日韩或全角字符时直接无缝拼接（""），否则补一个空格（" "）。
func tbpuSmartSeparator(left, right string) string {
	lRunes := []rune(strings.TrimSpace(left))
	rRunes := []rune(strings.TrimSpace(right))
	if len(lRunes) == 0 || len(rRunes) == 0 {
		return ""
	}
	last := lRunes[len(lRunes)-1]
	first := rRunes[0]
	if isTbpuNoSpaceRune(last) && isTbpuNoSpaceRune(first) {
		return ""
	}
	return " "
}

func isTbpuNoSpaceRune(r rune) bool {
	if (r >= 0x4E00 && r <= 0x9FFF) || // 中日韩统一表意文字（汉字）
		(r >= 0x3040 && r <= 0x30FF) || // 日文平假名与片假名
		(r >= 0xAC00 && r <= 0xD7AF) || // 韩文音节
		(r >= 0xFF01 && r <= 0xFF5E) { // 全角 ASCII 与标点符号
		return true
	}
	return isCJKOrPunct(r)
}
