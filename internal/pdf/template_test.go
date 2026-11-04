package pdf

import (
	"bytes"
	"testing"
)

// 模板打印的核心回归测试：确保「数据 → 单色位图 → PDF」这条链路始终可用。
// 中文能否正常输出取决于字体，内嵌子集字体保证 raster=true。

func sampleData() map[string]any {
	return map[string]any{
		"title": "销售出库单",
		"date":  "2026-11-04",
		"rows": []any{
			map[string]any{"name": "A4 复印纸", "qty": 10, "price": "25.00"},
			map[string]any{"name": "中性笔 0.5mm", "qty": 3, "price": "4.50"},
		},
	}
}

func TestBuildTemplatePDF(t *testing.T) {
	tpl := DefaultTemplate("A4")
	pdf, raster, err := BuildTemplatePDF(tpl, sampleData(), 200)
	if err != nil {
		t.Fatalf("生成 PDF 失败: %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.")) {
		t.Fatalf("输出不是合法 PDF 头: %q", pdf[:8])
	}
	if !bytes.Contains(pdf, []byte("/ImageMask true")) {
		t.Error("未使用 ImageMask 栅格页，中文可能无法正确输出")
	}
	if !raster {
		t.Error("未检测到可用字体，输出会降级为点阵字形")
	}
	if len(pdf) < 1000 {
		t.Errorf("PDF 体积异常: %d 字节", len(pdf))
	}
}

func TestBuildTemplatePreviewJPEG(t *testing.T) {
	tpl := DefaultTemplate("6寸")
	img, err := BuildTemplatePreviewJPEG(tpl, sampleData(), 600, 0)
	if err != nil {
		t.Fatalf("生成预览失败: %v", err)
	}
	if !bytes.HasPrefix(img, []byte{0xFF, 0xD8}) {
		t.Fatalf("预览不是 JPEG: % x", img[:4])
	}
}

func TestDefaultTemplatePaper(t *testing.T) {
	cases := map[string][2]float64{
		"A4":   {210, 297},
		"A5":   {148, 210},
		"A3":   {297, 420},
		"6寸":   {102, 152},
		"80mm": {80, 200},
	}
	for paper, want := range cases {
		w, h := PaperSizeMM(paper)
		if w != want[0] || h != want[1] {
			t.Errorf("%s 尺寸错误: got %.0f×%.0f, want %.0f×%.0f", paper, w, h, want[0], want[1])
		}
	}
}

// 单行数据（未提供 rows 时）应能渲染出一行记录。
func TestExtractRowsSingleRow(t *testing.T) {
	tpl := DefaultTemplate("A4")
	data := map[string]any{"name": "A4 纸", "qty": 2, "price": "50.00"}
	rows := extractRows(data, tpl.Table.Columns)
	if len(rows) != 1 || rows[0]["name"] != "A4 纸" {
		t.Fatalf("单行数据解析失败: %#v", rows)
	}
}

func TestRenderTextPlaceholder(t *testing.T) {
	got := RenderText("订单 {{code}} / {{ missing }}", map[string]any{"code": "A001"})
	if got != "订单 A001 / " {
		t.Errorf("占位符替换结果错误: %q", got)
	}
}
