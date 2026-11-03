package pdf

import (
	"fmt"
	"regexp"
	"strings"
)

// ---- 模板打印：表单式模板 → PDF ----
//
// 设计取舍：不引入 HTML→PDF 引擎（会增加镜像体积与外部依赖），
// 采用「毫米单位的表格式模板 + 字段占位符」的确定性渲染，输出尺寸精确、可直接打印。
//
// 渲染路线：
//   - 有中文字体 → 栅格渲染（Canvas 绘制文字/线条 → JPEG → PDF 单图页），任何打印机都不会乱码；
//   - 无中文字体 → 降级为矢量 CID 字体（STSong-Light + Adobe-GB1），并给出提示。
//
// 模板 JSON 结构（与 /print 接口的 template 参数一致）：
//
//	{
//	  "id":"receipt","name":"收货单",
//	  "page":{"width":210,"height":297},          // mm
//	  "fields":[
//	    {"key":"title","label":"标题","default":"收货单","x":20,"y":265,"width":170,"size":18,"align":"center"}
//	  ],
//	  "table":{                                    // 可选：明细表格
//	    "x":20,"y":200,"width":170,"row_height":8,
//	    "columns":[{"key":"name","title":"名称","width":70},{"key":"qty","title":"数量","align":"right"}]
//	  }
//	}
//
// 坐标原点为左下角（与 PDF 一致），单位 mm；data 中的 "rows" 为表格数据。

// TplColumn 表格列定义。
type TplColumn struct {
	Key   string  `json:"key"`
	Title string  `json:"title"`
	Width float64 `json:"width"` // mm，0 表示均分剩余宽度
	Align string  `json:"align"` // left/center/right
}

// TplField 字段定义。
type TplField struct {
	Key     string  `json:"key"`
	Label   string  `json:"label"`
	Default string  `json:"default"`
	X       float64 `json:"x"`     // mm
	Y       float64 `json:"y"`     // mm（基线，左下原点）
	Width   float64 `json:"width"` // mm，对齐区域宽度
	Size    float64 `json:"size"`  // pt
	Align   string  `json:"align"` // left/center/right
}

// TplTable 表格区域（Y 为表格顶边，向下生长）。
type TplTable struct {
	X         float64     `json:"x"`
	Y         float64     `json:"y"`
	Width     float64     `json:"width"`
	RowHeight float64     `json:"row_height"`
	Columns   []TplColumn `json:"columns"`
}

// TplPage 页面尺寸（mm）。
type TplPage struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Template 模板定义。
type Template struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Page      TplPage    `json:"page"`
	Fields    []TplField `json:"fields"`
	Table     *TplTable  `json:"table,omitempty"`
	UpdatedAt int64      `json:"updated_at,omitempty"` // 毫秒时间戳，由 service 层维护
}

// PaperSizeMM 常见纸张尺寸（mm）。
func PaperSizeMM(paper string) (float64, float64) {
	switch strings.ToUpper(strings.TrimSpace(paper)) {
	case "A3":
		return 297, 420
	case "A5":
		return 148, 210
	case "80MM":
		return 80, 200 // 80mm 热敏小票，单页默认 200mm（可按需调整）
	case "4寸":
		return 76, 102
	case "5寸", "5R":
		return 89, 127
	case "6寸", "6R":
		return 102, 152
	case "7寸", "7R":
		return 127, 178
	case "8寸", "8R":
		return 152, 203
	case "10寸", "10R":
		return 203, 254
	default: // A4
		return 210, 297
	}
}

// DefaultTemplate 生成指定纸张的初始模板（含标题/日期/明细表格骨架）。
func DefaultTemplate(paper string) *Template {
	w, h := PaperSizeMM(paper)
	m := 20.0
	return &Template{
		ID:   "tpl_" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(paper), " ", "")),
		Name: strings.TrimSpace(paper) + " 模板",
		Page: TplPage{Width: w, Height: h},
		Fields: []TplField{
			{Key: "title", Label: "标题", Default: "打印单据", X: m, Y: h - 25, Width: w - 2*m, Size: 18, Align: "center"},
			{Key: "date", Label: "日期", Default: "", X: w - m - 50, Y: h - 40, Width: 50, Size: 10.5, Align: "right"},
		},
		Table: &TplTable{
			X: m, Y: h - 60, Width: w - 2*m, RowHeight: 8,
			Columns: []TplColumn{
				{Key: "name", Title: "名称", Width: (w - 2*m) * 0.5},
				{Key: "qty", Title: "数量", Align: "right"},
				{Key: "price", Title: "金额", Align: "right"},
			},
		},
	}
}

var placeholderRe = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.\-]+)\s*\}\}`)

// RenderText 用 data 替换 {{key}} 占位符；未提供的字段替换为空串。
func RenderText(text string, data map[string]any) string {
	return placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		key := placeholderRe.FindStringSubmatch(m)[1]
		if data != nil {
			if v, ok := data[key]; ok && v != nil {
				return fmt.Sprint(v)
			}
		}
		return ""
	})
}

// renderFieldValue 取字段值：data[key] 优先，其次默认值（默认值同样支持占位符）。
func renderFieldValue(f TplField, data map[string]any) string {
	if data != nil {
		if v, ok := data[f.Key]; ok && v != nil {
			return fmt.Sprint(v)
		}
	}
	return RenderText(f.Default, data)
}

// NormalizeTemplate 补齐缺省值（页面尺寸为 0 时按 A4）。
func NormalizeTemplate(t *Template) *Template {
	if t == nil {
		return DefaultTemplate("A4")
	}
	if t.Page.Width <= 0 || t.Page.Height <= 0 {
		w, h := PaperSizeMM("A4")
		t.Page.Width, t.Page.Height = w, h
	}
	if t.Name == "" {
		t.Name = "未命名模板"
	}
	return t
}

// BuildTemplatePDF 按模板与数据生成 PDF，返回 PDF 字节与「是否已栅格化」。
func BuildTemplatePDF(tpl *Template, data map[string]any, dpi float64) ([]byte, bool, error) {
	tpl = NormalizeTemplate(tpl)
	if dpi <= 0 {
		dpi = 200
	}
	c := NewCanvas(tpl.Page.Width, tpl.Page.Height, dpi)
	c.renderTemplate(tpl, data)
	return BuildMaskPDF(c.Width(), c.Height(), c.Bits(), dpi), c.HasFont(), nil
}

// BuildTemplatePreviewJPEG 生成模板预览图（PNG→JPEG，供后台画布预览/打印核对）。
func BuildTemplatePreviewJPEG(tpl *Template, data map[string]any, maxWidth int) ([]byte, error) {
	tpl = NormalizeTemplate(tpl)
	// 预览按 96dpi 出图，宽度过大时相应降 dpi
	dpi := 96.0
	if maxWidth > 0 {
		px := tpl.Page.Width / 25.4 * dpi
		if px > float64(maxWidth) {
			dpi = dpi * float64(maxWidth) / px
		}
	}
	if dpi < 40 {
		dpi = 40
	}
	c := NewCanvas(tpl.Page.Width, tpl.Page.Height, dpi)
	c.renderTemplate(tpl, data)
	return BuildMaskJPEG(c.Width(), c.Height(), c.Bits())

}

// renderTemplate 在栅格画布上绘制模板内容（pt 坐标，左上原点）。
func (c *Canvas) renderTemplate(tpl *Template, data map[string]any) {
	hPt := MMToPt(tpl.Page.Height)
	wPt := MMToPt(tpl.Page.Width)
	c.StrokeRect(MMToPt(8), MMToPt(8), wPt-MMToPt(16), hPt-MMToPt(16), 0.6)

	for _, f := range tpl.Fields {
		size := f.Size
		if size <= 0 {
			size = templateFontSize
		}
		text := renderFieldValue(f, data)
		if text == "" {
			continue
		}
		w := f.Width
		if w <= 0 {
			w = 80
		}
		text = clampText(text, w, size)
		// 左下原点(基线) → 画布左上原点(文字顶边)
		x := f.X
		y := tpl.Page.Height - f.Y - size*25.4/72
		switch strings.ToLower(f.Align) {
		case "center":
			c.DrawText(text, MMToPt(x+w/2), MMToPt(y), size, "center")
		case "right":
			c.DrawText(text, MMToPt(x+w), MMToPt(y), size, "right")
		default:
			c.DrawText(text, MMToPt(x), MMToPt(y), size, "left")
		}
	}

	if tpl.Table != nil && len(tpl.Table.Columns) > 0 {
		c.renderTable(tpl, data)
	}
}

// renderTable 在画布上绘制表格（表头 + 数据行，超出页面下边距则停止）。
//
// 坐标约定：模板坐标原点在页面左下角，t.Y 表示「表格顶边距页面底部的高度」；
// 画布为左上原点，故表格顶边的画布 Y = 页高 - t.Y，行从该位置向下生长。
func (c *Canvas) renderTable(tpl *Template, data map[string]any) {
	t := tpl.Table
	total := t.Width
	if total <= 0 {
		total = tpl.Page.Width - 40
	}
	widths := columnWidths(t.Columns, total)
	rowH := t.RowHeight
	if rowH <= 0 {
		rowH = 8
	}
	rows := extractRows(data, t.Columns)

	// 表头顶边（画布左上原点坐标）
	topMM := tpl.Page.Height - t.Y
	if topMM < 0 {
		topMM = 0
	}
	limitMM := tpl.Page.Height - 8 // 页面下边距：再往下就不画了

	// 表头在上，数据行依次向下（画布为左上原点，行向下生长）
	drawRow(c, t.X, topMM, rowH, widths, t.Columns, nil, true, 10)
	topMM += rowH
	for _, row := range rows {
		if topMM+rowH > limitMM {
			break
		}
		drawRow(c, t.X, topMM, rowH, widths, t.Columns, row, false, 10)
		topMM += rowH
	}
}

// drawRow 绘制一行（含外框与单元格文字）。topMM 为该行的顶边（画布左上原点）。
func drawRow(c *Canvas, x, topMM, rowH float64, widths []float64, cols []TplColumn, row map[string]any, header bool, size float64) {
	c.StrokeRect(MMToPt(x), MMToPt(topMM), MMToPt(sum(widths)), MMToPt(rowH), 0.5)
	px := x
	for i, col := range cols {
		v := ""
		if header {
			v = col.Title
		} else if row != nil {
			if raw, ok := row[col.Key]; ok && raw != nil {
				v = fmt.Sprint(raw)
			}
		}
		v = clampText(v, widths[i]-3, size)
		if v != "" {
			ty := topMM + (rowH-size*25.4/72)/2
			switch strings.ToLower(col.Align) {
			case "right":
				c.DrawText(v, MMToPt(px+widths[i]-1.5), MMToPt(ty), size, "right")
			case "center":
				c.DrawText(v, MMToPt(px+widths[i]/2), MMToPt(ty), size, "center")
			default:
				c.DrawText(v, MMToPt(px+1.5), MMToPt(ty), size, "left")
			}
		}
		px += widths[i]
	}
}

// columnWidths 计算列宽（显式宽度优先，剩余均分）。
func columnWidths(cols []TplColumn, total float64) []float64 {
	widths := make([]float64, len(cols))
	var fixed float64
	var flex int
	for i, c := range cols {
		if c.Width > 0 {
			widths[i] = c.Width
			fixed += c.Width
		} else {
			flex++
		}
	}
	if flex > 0 {
		rest := total - fixed
		if rest <= 0 {
			rest = total
		}
		for i := range widths {
			if widths[i] <= 0 {
				widths[i] = rest / float64(flex)
			}
		}
	}
	return widths
}

func sum(v []float64) float64 {
	var s float64
	for _, x := range v {
		s += x
	}
	return s
}

// clampText 按可用宽度（mm）截断文本，超出部分以「…」结尾。
func clampText(text string, widthMM, size float64) string {
	if text == "" || widthMM <= 0 {
		return text
	}
	if TextWidthMM(text, size) <= widthMM {
		return text
	}
	r := []rune(text)
	for len(r) > 1 {
		r = r[:len(r)-1]
		if TextWidthMM(string(r)+"…", size) <= widthMM {
			return string(r) + "…"
		}
	}
	return string(r)
}

// extractRows 从 data["rows"] 取表格数据。
//
// 兼容单行写法：未提供 rows 时，若 data 里直接带了列键（如 name/qty/price），
// 就把这些值当成一行数据，方便「一行小票」直接补打。
func extractRows(data map[string]any, cols []TplColumn) []map[string]any {
	if data == nil {
		return nil
	}
	raw, ok := data["rows"]
	if !ok || raw == nil {
		row := map[string]any{}
		for _, c := range cols {
			if v, ok := data[c.Key]; ok && v != nil {
				row[c.Key] = v
			}
		}
		if len(row) > 0 {
			return []map[string]any{row}
		}
		return nil
	}
	switch v := raw.(type) {
	case []map[string]any:
		return v
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}
