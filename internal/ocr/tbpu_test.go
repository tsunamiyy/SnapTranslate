package ocr

import "testing"

func TestTbpuMergeParaCJKAndIndent(t *testing.T) {
	raw := []TextBlock{
		// 首行向右缩进约 2 个汉字（x=60，行高 20），第二行顶格（x=20），应无缝合并为同一中文自然段
		{Text: "这是一个支持首行缩进的自然段", X: 60, Y: 10, Width: 280, Height: 20, LineCount: 1},
		{Text: "第二行紧接其后应当无缝拼接为一段。", X: 20, Y: 36, Width: 320, Height: 20, LineCount: 1},
		// 下方间距较大，应保持为独立的第二段
		{Text: "这是完全独立的第二段内容。", X: 20, Y: 96, Width: 260, Height: 20, LineCount: 1},
	}

	got := ProcessTextBlocks(raw, nil, true)
	if len(got) != 2 {
		t.Fatalf("expected 2 paragraphs, got %d: %+v", len(got), got)
	}
	wantFirst := "这是一个支持首行缩进的自然段第二行紧接其后应当无缝拼接为一段。"
	if got[0].Text != wantFirst {
		t.Fatalf("unexpected first paragraph:\ngot:  %q\nwant: %q", got[0].Text, wantFirst)
	}
	if got[0].LineCount != 2 {
		t.Fatalf("expected LineCount=2, got %d", got[0].LineCount)
	}
}

func TestTbpuMergeParaEnglishSpacing(t *testing.T) {
	raw := []TextBlock{
		{Text: "In a Retrieval-Augmented Generation", X: 10, Y: 10, Width: 310, Height: 20, LineCount: 1},
		{Text: "pipeline, long text is split into chunks.", X: 10, Y: 38, Width: 330, Height: 20, LineCount: 1},
	}

	got := ProcessTextBlocks(raw, nil, true)
	if len(got) != 1 {
		t.Fatalf("expected 1 merged English paragraph, got %d", len(got))
	}
	want := "In a Retrieval-Augmented Generation pipeline, long text is split into chunks."
	if got[0].Text != want {
		t.Fatalf("unexpected English merge:\ngot:  %q\nwant: %q", got[0].Text, want)
	}
}

func TestTbpuProtectsShortMenuItems(t *testing.T) {
	raw := []TextBlock{
		{Text: "关于", X: 40, Y: 10, Width: 42, Height: 20, LineCount: 1},
		{Text: "外观", X: 40, Y: 36, Width: 42, Height: 20, LineCount: 1},
		{Text: "快捷键", X: 40, Y: 62, Width: 62, Height: 20, LineCount: 1},
	}

	got := ProcessTextBlocks(raw, nil, true)
	if len(got) != 3 {
		t.Fatalf("expected 3 separate menu items, got %d: %+v", len(got), got)
	}
}

func TestTbpuMergeLineHorizontal(t *testing.T) {
	raw := []TextBlock{
		{Text: "Hello", X: 10, Y: 20, Width: 50, Height: 20, LineCount: 1},
		{Text: "World", X: 70, Y: 21, Width: 55, Height: 20, LineCount: 1},
	}

	got := ProcessTextBlocks(raw, nil, false)
	if len(got) != 1 {
		t.Fatalf("expected 1 merged line, got %d", len(got))
	}
	if got[0].Text != "Hello World" {
		t.Fatalf("unexpected merged line: %q", got[0].Text)
	}
}
