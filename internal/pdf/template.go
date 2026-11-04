package pdf

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/skip2/go-qrcode"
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
	X       float64 `json:"x"`                // mm
	Y       float64 `json:"y"`                // mm（基线，左下原点）
	Width   float64 `json:"width"`            // mm，对齐区域宽度
	Height  float64 `json:"height,omitempty"` // mm，图形/二维码高度
	Size    float64 `json:"size"`             // pt
	Align   string  `json:"align"`            // left/center/right
	Kind    string  `json:"kind,omitempty"`   // text/rect/ellipse/line/image/barcode/qrcode/pagenum
	Level   string  `json:"level,omitempty"`  // qrcode 纠错等级 L/M/Q/H（空=M）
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

// TemplatePage 单页定义（字段 + 可选表格）。
type TemplatePage struct {
	Page   TplPage    `json:"page"`
	Fields []TplField `json:"fields"`
	Table  *TplTable  `json:"table,omitempty"`
}

// Template 模板定义。
// 兼容旧版单页扁平结构（page/fields/table），同时支持多页（pages）。
type Template struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Page      TplPage        `json:"page,omitempty"`       // 兼容旧：首页尺寸
	Fields    []TplField     `json:"fields,omitempty"`     // 兼容旧：首页字段
	Table     *TplTable      `json:"table,omitempty"`      // 兼容旧：首页表格
	Pages     []TemplatePage `json:"pages,omitempty"`      // 多页
	UpdatedAt int64          `json:"updated_at,omitempty"` // 毫秒时间戳，由 service 层维护
}

// PaperSizeMM 常见纸张尺寸（mm）。
//
// 与前端 admin.html 的 TPL_PAPER_LIST 是同一份规格表的两端实现，
// 由 paper_test.go 解析前端清单逐项比对，防止两边漂移。
// 支持三类写法：标准/照片/小票固定名称，以及 "241x140" 这样的「宽x高」直写。
func PaperSizeMM(paper string) (float64, float64) {
	p := strings.ToUpper(strings.TrimSpace(paper))
	switch p {
	case "A4":
		return 210, 297
	case "A3":
		return 297, 420
	case "A5":
		return 148, 210
	case "B4":
		return 250, 353
	case "B5":
		return 176, 250
	case "LETTER":
		return 216, 279
	case "LEGAL":
		return 216, 356
	case "80MM", "80MM小票":
		return 80, 200 // 80mm 热敏小票，单页默认 200mm（长度可改）
	case "58MM", "58MM小票":
		return 58, 200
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
	}
	// 「宽x高」直写（如 241x140 / 100x150）
	if i := strings.IndexAny(p, "X×"); i > 0 {
		w, errW := strconv.ParseFloat(strings.TrimSpace(p[:i]), 64)
		h, errH := strconv.ParseFloat(strings.TrimSpace(p[i+1:]), 64)
		if errW == nil && errH == nil && w > 0 && h > 0 {
			return w, h
		}
	}
	return 210, 297 // 兜底 A4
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

// NormalizeTemplate 补齐缺省值，并把旧版单页结构迁移为多页 pages。
func NormalizeTemplate(t *Template) *Template {
	if t == nil {
		return DefaultTemplate("A4")
	}
	// 旧版单页扁平结构 → 多页
	if len(t.Pages) == 0 {
		if t.Page.Width > 0 && t.Page.Height > 0 {
			t.Pages = []TemplatePage{{Page: t.Page, Fields: t.Fields, Table: t.Table}}
		}
	}
	if len(t.Pages) == 0 {
		w, h := PaperSizeMM("A4")
		t.Pages = []TemplatePage{{Page: TplPage{Width: w, Height: h}}}
	}
	for i := range t.Pages {
		p := &t.Pages[i]
		if p.Page.Width <= 0 || p.Page.Height <= 0 {
			w, h := PaperSizeMM("A4")
			p.Page.Width, p.Page.Height = w, h
		}
		if p.Fields == nil {
			p.Fields = []TplField{}
		}
	}
	if t.Name == "" {
		t.Name = "未命名模板"
	}
	return t
}

// BuildTemplatePDF 按模板与数据生成多页 PDF，返回 PDF 字节与「是否已栅格化」。
func BuildTemplatePDF(tpl *Template, data map[string]any, dpi float64) ([]byte, bool, error) {
	tpl = NormalizeTemplate(tpl)
	if dpi <= 0 {
		dpi = 200
	}
	pages := make([]MaskPage, 0, len(tpl.Pages))
	hasFont := false
	for i := range tpl.Pages {
		pg := &tpl.Pages[i]
		c := NewCanvas(pg.Page.Width, pg.Page.Height, dpi)
		c.renderTemplatePage(pg, data, i+1, len(tpl.Pages))
		if c.HasFont() {
			hasFont = true
		}
		pages = append(pages, MaskPage{W: c.Width(), H: c.Height(), Bits: c.Bits()})
	}
	return BuildMaskPDFPages(pages, dpi), hasFont, nil
}

// BuildTemplatePreviewJPEG 生成模板某页预览图（JPEG，供后台画布预览/打印核对）。
// page 为 0 起页码，越界时回退到 0。
func BuildTemplatePreviewJPEG(tpl *Template, data map[string]any, maxWidth, page int) ([]byte, error) {
	tpl = NormalizeTemplate(tpl)
	if page < 0 || page >= len(tpl.Pages) {
		page = 0
	}
	pg := &tpl.Pages[page]
	// 预览按 96dpi 出图，宽度过大时相应降 dpi
	dpi := 96.0
	if maxWidth > 0 {
		px := pg.Page.Width / 25.4 * dpi
		if px > float64(maxWidth) {
			dpi = dpi * float64(maxWidth) / px
		}
	}
	if dpi < 40 {
		dpi = 40
	}
	c := NewCanvas(pg.Page.Width, pg.Page.Height, dpi)
	c.renderTemplatePage(pg, data, page+1, len(tpl.Pages))
	return BuildMaskJPEG(c.Width(), c.Height(), c.Bits())
}

// BuildCodeImage 渲染单个二维码/条码字段为 JPEG，供设计器「码生成器」实时预览。
//
// 关键点：预览必须与打印同源。前端另用 JS 库画码会出现「预览能扫、打出来扫不出」，
// 因此生成器预览统一走后端这条渲染链路（与 BuildTemplatePDF 同一个 renderField）。
func BuildCodeImage(kind, content string, wMM, hMM float64, dpi float64) ([]byte, error) {
	if content == "" {
		return nil, fmt.Errorf("内容为空")
	}
	if wMM <= 0 {
		wMM = 30
	}
	if hMM <= 0 {
		hMM = 30
	}
	if dpi <= 0 {
		dpi = 300
	}
	c := NewCanvas(wMM, hMM, dpi)
	pg := &TemplatePage{Page: TplPage{Width: wMM, Height: hMM}}
	f := TplField{Key: "__code", X: 0, Y: 0, Width: wMM, Height: hMM, Size: 10, Kind: strings.ToLower(kind)}
	c.renderField(&f, pg, map[string]any{"__code": content}, 1, 1)
	return BuildMaskJPEG(c.Width(), c.Height(), c.Bits())
}

// renderTemplatePage 在栅格画布上绘制单页内容（pt 坐标，左上原点）。
func (c *Canvas) renderTemplatePage(pg *TemplatePage, data map[string]any, pageNo, pageTotal int) {
	hPt := MMToPt(pg.Page.Height)
	wPt := MMToPt(pg.Page.Width)
	c.StrokeRect(MMToPt(8), MMToPt(8), wPt-MMToPt(16), hPt-MMToPt(16), 0.6)

	for _, f := range pg.Fields {
		c.renderField(&f, pg, data, pageNo, pageTotal)
	}

	if pg.Table != nil && len(pg.Table.Columns) > 0 {
		c.renderTable(pg, data)
	}
}

// renderField 按字段类型绘制。
func (c *Canvas) renderField(f *TplField, pg *TemplatePage, data map[string]any, pageNo, pageTotal int) {
	kind := strings.ToLower(f.Kind)
	if kind == "" {
		kind = "text"
	}
	// 左下原点(基线) → 画布左上原点(顶边)
	x := f.X
	y := pg.Page.Height - f.Y
	h := f.Height
	if h <= 0 {
		h = f.Size * 25.4 / 72 * 1.5
	}

	switch kind {
	case "rect":
		if h <= 0 {
			h = 10
		}
		c.StrokeRect(MMToPt(x), MMToPt(y-h), MMToPt(f.Width), MMToPt(h), 0.8)
		return
	case "ellipse":
		c.StrokeEllipse(MMToPt(x), MMToPt(y-h), MMToPt(f.Width), MMToPt(h), 0.8)
		return
	case "line":
		if h <= 0 {
			h = 0
		}
		c.DrawLine(MMToPt(x), MMToPt(y), MMToPt(x+f.Width), MMToPt(y), 0.8)
		return
	case "qrcode":
		content := renderFieldValue(*f, data)
		if content == "" {
			content = "https://printbox.local"
		}
		if qr, err := qrcode.New(content, qrRecoveryLevel(f.Level)); err == nil {
			c.DrawImageMask(qr.Image(256), MMToPt(x), MMToPt(y-h), MMToPt(f.Width), MMToPt(h))
		}
		return
	case "pagenum":
		text := renderPageNum(f, pageNo, pageTotal)
		c.drawFieldText(f, pg, text)
		return
	case "barcode":
		// 条码按 CODE128 真实绘制；内容不可编码时退回文本，避免整页空白。
		content := renderFieldValue(*f, data)
		if content == "" {
			return
		}
		bw := f.Width
		if bw <= 0 {
			bw = 60
		}
		img, err := Code128Image(content, int(MMToPt(bw)*c.scale), int(MMToPt(h)*c.scale))
		if err != nil {
			c.drawFieldText(f, pg, content)
			return
		}
		c.DrawImageMask(img, MMToPt(x), MMToPt(y-h), MMToPt(bw), MMToPt(h))
		return
	default: // text / image / barcode 等统一按文本渲染（image/barcode 有值时画文字占位）
		text := renderFieldValue(*f, data)
		if text == "" {
			return
		}
		c.drawFieldText(f, pg, text)
	}
}

// qrRecoveryLevel 把 L/M/Q/H 映射到 go-qrcode 的纠错等级（未知值按 M）。
func qrRecoveryLevel(level string) qrcode.RecoveryLevel {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "L":
		return qrcode.Low
	case "Q":
		return qrcode.High
	case "H":
		return qrcode.Highest
	default:
		return qrcode.Medium
	}
}

// drawFieldText 按字段对齐方式绘制文本。
func (c *Canvas) drawFieldText(f *TplField, pg *TemplatePage, text string) {
	size := f.Size
	if size <= 0 {
		size = templateFontSize
	}
	w := f.Width
	if w <= 0 {
		w = 80
	}
	text = clampText(text, w, size)
	x := f.X
	y := pg.Page.Height - f.Y - size*25.4/72
	switch strings.ToLower(f.Align) {
	case "center":
		c.DrawText(text, MMToPt(x+w/2), MMToPt(y), size, "center")
	case "right":
		c.DrawText(text, MMToPt(x+w), MMToPt(y), size, "right")
	default:
		c.DrawText(text, MMToPt(x), MMToPt(y), size, "left")
	}
}

// renderPageNum 页码字段：default 支持 {page} / {total} 占位符。
func renderPageNum(f *TplField, pageNo, pageTotal int) string {
	format := f.Default
	if strings.TrimSpace(format) == "" {
		format = "第 {page} 页 / 共 {total} 页"
	}
	format = strings.ReplaceAll(format, "{page}", fmt.Sprint(pageNo))
	format = strings.ReplaceAll(format, "{total}", fmt.Sprint(pageTotal))
	return format
}

// renderTable 在画布上绘制表格（表头 + 数据行，超出页面下边距则停止）。
//
// 坐标约定：模板坐标原点在页面左下角，t.Y 表示「表格顶边距页面底部的高度」；
// 画布为左上原点，故表格顶边的画布 Y = 页高 - t.Y，行从该位置向下生长。
func (c *Canvas) renderTable(pg *TemplatePage, data map[string]any) {
	t := pg.Table
	total := t.Width
	if total <= 0 {
		total = pg.Page.Width - 40
	}
	widths := columnWidths(t.Columns, total)
	rowH := t.RowHeight
	if rowH <= 0 {
		rowH = 8
	}
	rows := extractRows(data, t.Columns)

	// 表头顶边（画布左上原点坐标）
	topMM := pg.Page.Height - t.Y
	if topMM < 0 {
		topMM = 0
	}
	limitMM := pg.Page.Height - 8 // 页面下边距：再往下就不画了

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
