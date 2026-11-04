package service

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"printbox/internal/pdf"
	"printbox/internal/printer"
	"printbox/internal/store"
)

// ---- 模板打印：模板增删改查 + 渲染打印 ----
//
// 存储：settings 表中的 JSON（templates），键为模板 ID。
// 渲染：pdf.BuildTemplatePDF（单色栅格，不依赖阅读器字体）。
// 数据：调用方传入 data（map），支持 {{字段}} 占位符与 rows 明细表。

// TemplateList 返回全部模板（按更新时间倒序）。
func (s *Service) TemplateList() ([]*pdf.Template, error) {
	var list []*pdf.Template
	if err := s.store.GetJSONSetting("templates", &list); err != nil {
		return nil, err
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].UpdatedAt > list[j].UpdatedAt })
	return list, nil
}

// GetTemplate 按 ID 取模板。
func (s *Service) GetTemplate(id string) (*pdf.Template, error) {
	list, err := s.TemplateList()
	if err != nil {
		return nil, err
	}
	for _, t := range list {
		if t.ID == id {
			return t, nil
		}
	}
	return nil, fmt.Errorf("模板不存在：%s", id)
}

// SaveTemplate 新建/更新模板（ID 为空则创建）。
func (s *Service) SaveTemplate(t *pdf.Template) (*pdf.Template, error) {
	if t == nil {
		return nil, fmt.Errorf("模板不能为空")
	}
	t = pdf.NormalizeTemplate(t)
	if t.Name == "" {
		return nil, fmt.Errorf("模板名称不能为空")
	}
	list, err := s.TemplateList()
	if err != nil {
		return nil, err
	}
	t.UpdatedAt = time.Now().UnixMilli()
	if t.ID == "" {
		t.ID = "tpl_" + uuid.NewString()[:8]
		list = append(list, t)
	} else {
		found := false
		for i, old := range list {
			if old.ID == t.ID {
				list[i] = t
				found = true
				break
			}
		}
		if !found {
			list = append(list, t)
		}
	}
	if err := s.store.SetJSONSetting("templates", list); err != nil {
		return nil, err
	}
	return t, nil
}

// DeleteTemplate 删除模板。
func (s *Service) DeleteTemplate(id string) error {
	list, err := s.TemplateList()
	if err != nil {
		return err
	}
	out := make([]*pdf.Template, 0, len(list))
	found := false
	for _, t := range list {
		if t.ID == id {
			found = true
			continue
		}
		out = append(out, t)
	}
	if !found {
		return fmt.Errorf("模板不存在：%s", id)
	}
	if err := s.store.SetJSONSetting("templates", out); err != nil {
		return err
	}
	// 级联删除该模板下的打印数据，避免留下孤儿记录
	return s.store.DeleteTemplateRecordsByTemplate(id)
}

// TemplatePrintRequest 模板打印请求。
type TemplatePrintRequest struct {
	TemplateID string         `json:"template_id"`
	Template   *pdf.Template  `json:"template"` // 可选：不落库的一次性模板
	Data       map[string]any `json:"data"`
	Copies     int            `json:"copies"`
	Printer    string         `json:"printer"`
	PaperSize  string         `json:"paper_size"`
	DPI        float64        `json:"dpi"`
	// SaveFile 为 true 时仅生成 PDF 落盘并返回 job_id（不直接打印），便于先预览再打印。
	SaveFile bool `json:"save_file"`
}

// TemplatePrintResult 模板打印结果。
type TemplatePrintResult struct {
	JobID    string `json:"job_id"`
	Filename string `json:"filename"`
	Pages    int    `json:"pages"`
	Raster   bool   `json:"raster"` // 是否走了单色栅格渲染（有中文字体）
	Printed  bool   `json:"printed"`
}

// RenderTemplatePDF 渲染模板为 PDF（并返回是否栅格化）。
func (s *Service) RenderTemplatePDF(t *pdf.Template, data map[string]any, dpi float64) ([]byte, bool, error) {
	return pdf.BuildTemplatePDF(pdf.NormalizeTemplate(t), data, dpi)
}

// TemplatePreview 生成模板某页预览图（JPEG），供后台画布展示。
func (s *Service) TemplatePreview(t *pdf.Template, data map[string]any, maxWidth, page int) ([]byte, error) {
	return pdf.BuildTemplatePreviewJPEG(pdf.NormalizeTemplate(t), data, maxWidth, page)
}

// TemplatePrint 执行模板打印。
func (s *Service) TemplatePrint(req TemplatePrintRequest) (*TemplatePrintResult, error) {
	var tpl *pdf.Template
	if req.Template != nil {
		tpl = req.Template
	} else {
		var err error
		tpl, err = s.GetTemplate(req.TemplateID)
		if err != nil {
			return nil, err
		}
	}
	dpi := req.DPI
	if dpi <= 0 {
		dpi = 200
	}
	data, raster, err := s.RenderTemplatePDF(tpl, req.Data, dpi)
	if err != nil {
		return nil, err
	}

	paper := req.PaperSize
	if paper == "" {
		paper = s.cfg.Printer.PaperSize
	}
	printerName := req.Printer
	if printerName == "" {
		printerName = s.cfg.Printer.Name
	}
	copies := req.Copies
	if copies <= 0 {
		copies = 1
	}
	filename := tpl.Name + ".pdf"
	path, err := s.saveUpload(filename, data)
	if err != nil {
		return nil, err
	}

	jobID := uuid.NewString()
	res := &TemplatePrintResult{JobID: jobID, Filename: filename, Pages: len(pdf.NormalizeTemplate(tpl).Pages), Raster: raster}
	if req.SaveFile {
		return res, nil
	}

	pjob := printer.Job{
		ID:          jobID,
		Content:     data,
		PaperSize:   paper,
		Copies:      copies,
		PrinterName: printerName,
	}
	if err := s.engine.Print(pjob); err != nil {
		return res, err
	}
	res.Printed = true

	now := time.Now().Unix()
	j := &store.Job{
		ID:        jobID,
		Code:      genNumeric(6),
		Filename:  filename,
		FilePath:  path,
		Status:    "printed",
		Printer:   s.displayPrinterName(printerName),
		Copies:    copies,
		PaperSize: paper,
		PayStatus: "confirmed",
		PayMethod: "template",
		Template:  tpl.Name,
		CreatedAt: now,
		PrintedAt: now,
	}
	if err := s.store.CreateJob(j); err != nil {
		return res, err
	}
	return res, nil
}

// TemplateFontInfo 模板打印字体信息（供后台提示）。
func TemplateFontInfo() map[string]any {
	info := pdf.FontDiagnostics()
	if p := pdf.CJKFontPath(); p != "" {
		if st, err := os.Stat(p); err == nil {
			info["modified"] = st.ModTime().Format(time.RFC3339)
		}
	}
	return info
}

// ================= 模板打印数据（记录） =================
//
// 一个模板 = 一套版式；一条记录 = 一份要打印的业务数据（如一张销售单）。
// 记录支持增删改查、批量删除、批量打印。

// TemplateRecordInput 新增/更新记录的入参。
type TemplateRecordInput struct {
	ID         string         `json:"id"`
	TemplateID string         `json:"template_id"`
	Title      string         `json:"title"`
	Data       map[string]any `json:"data"`
	Copies     int            `json:"copies"` // 默认打印份数，未填按 1
}

// ClampCopies 把份数收敛到 1~99，避免 0 份或超大值。
func ClampCopies(n int) int {
	if n <= 0 {
		return 1
	}
	if n > 99 {
		return 99
	}
	return n
}

// TemplateRecordList 列出某模板的记录（templateID 为空列出全部）。
func (s *Service) TemplateRecordList(templateID string) ([]*store.TemplateRecord, error) {
	return s.store.ListTemplateRecords(templateID)
}

// GetTemplateRecord 按 ID 取记录。
func (s *Service) GetTemplateRecord(id string) (*store.TemplateRecord, error) {
	r, err := s.store.GetTemplateRecord(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("打印数据不存在：%s", id)
	}
	return r, nil
}

// SaveTemplateRecord 新建/更新记录。Title 为空时按数据自动生成。
func (s *Service) SaveTemplateRecord(in TemplateRecordInput) (*store.TemplateRecord, error) {
	if in.TemplateID == "" {
		return nil, fmt.Errorf("请先选择模板")
	}
	if _, err := s.GetTemplate(in.TemplateID); err != nil {
		return nil, err
	}
	rec := &store.TemplateRecord{ID: in.ID, TemplateID: in.TemplateID, Title: strings.TrimSpace(in.Title), Data: in.Data, Copies: ClampCopies(in.Copies)}
	if rec.ID == "" {
		rec.ID = "rec_" + uuid.NewString()[:8]
	}
	if rec.Data == nil {
		rec.Data = map[string]any{}
	}
	if rec.Title == "" {
		rec.Title = recordAutoTitle(rec.Data)
	}
	if err := s.store.SaveTemplateRecord(rec); err != nil {
		return nil, err
	}
	return rec, nil
}

// recordAutoTitle 自动生成记录标题：优先 title/name 字段，其次首个非空字段值。
func recordAutoTitle(data map[string]any) string {
	for _, k := range []string{"title", "name", "code", "order_no", "order_id"} {
		if v, ok := data[k]; ok && v != nil && fmt.Sprint(v) != "" {
			return fmt.Sprint(v)
		}
	}
	// 兜底：跳过日期/时间与明细行，按字母序取第一个有值的普通字段
	skip := map[string]bool{"rows": true, "date": true, "time": true, "datetime": true, "created_at": true}
	keys := make([]string, 0, len(data))
	for k, v := range data {
		if skip[k] || v == nil || fmt.Sprint(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		return fmt.Sprint(data[k])
	}
	return "未命名数据"
}

// DeleteTemplateRecord 删除单条记录。
func (s *Service) DeleteTemplateRecord(id string) error {
	return s.store.DeleteTemplateRecord(id)
}

// DeleteTemplateRecords 批量删除记录。
func (s *Service) DeleteTemplateRecords(ids []string) error {
	if len(ids) == 0 {
		return fmt.Errorf("请选择要删除的数据")
	}
	return s.store.DeleteTemplateRecords(ids)
}

// TemplateRecordCount 返回各模板的记录数（key 为模板 ID）。
func (s *Service) TemplateRecordCount() (map[string]int, error) {
	out := map[string]int{}
	list, err := s.TemplateList()
	if err != nil {
		return out, err
	}
	for _, t := range list {
		n, err := s.store.CountTemplateRecords(t.ID)
		if err != nil {
			return out, err
		}
		out[t.ID] = n
	}
	return out, nil
}

// TemplateRecordPrintRequest 批量打印记录。
type TemplateRecordPrintRequest struct {
	IDs     []string `json:"ids"`
	Copies  int      `json:"copies"`
	Printer string   `json:"printer"`
	DPI     float64  `json:"dpi"`
}

// TemplateRecordPrintResult 批量打印结果。
type TemplateRecordPrintResult struct {
	Total   int      `json:"total"`
	Success int      `json:"success"`
	Failed  int      `json:"failed"`
	Jobs    []string `json:"jobs"`
	Errors  []string `json:"errors,omitempty"`
}

// PrintTemplateRecords 按记录批量打印：逐条套用所属模板渲染并发送。
func (s *Service) PrintTemplateRecords(req TemplateRecordPrintRequest) (*TemplateRecordPrintResult, error) {
	if len(req.IDs) == 0 {
		return nil, fmt.Errorf("请选择要打印的数据")
	}
	res := &TemplateRecordPrintResult{Total: len(req.IDs)}
	for _, id := range req.IDs {
		rec, err := s.GetTemplateRecord(id)
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, err.Error())
			continue
		}
		// 份数语义：请求里显式给了就用请求值，否则用该条数据的默认份数。
		copies := req.Copies
		if copies <= 0 {
			copies = rec.Copies
		}
		r, err := s.TemplatePrint(TemplatePrintRequest{
			TemplateID: rec.TemplateID,
			Data:       rec.Data,
			Copies:     ClampCopies(copies),
			Printer:    req.Printer,
			DPI:        req.DPI,
		})
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, rec.Title+"："+err.Error())
			continue
		}
		res.Success++
		res.Jobs = append(res.Jobs, r.JobID)
	}
	return res, nil
}

// ================= 模板导入 / 导出 =================

// TemplatePackage 模板导出包（单个或批量）。
type TemplatePackage struct {
	Version   int                   `json:"version"`
	Exported  int64                 `json:"exported_at"`
	App       string                `json:"app"`
	Templates []*pdf.Template       `json:"templates"`
	Records   []TemplateRecordInput `json:"records,omitempty"`
}

// ExportTemplates 导出模板（ids 为空导出全部），可选连带打印数据。
func (s *Service) ExportTemplates(ids []string, withRecords bool) (*TemplatePackage, error) {
	list, err := s.TemplateList()
	if err != nil {
		return nil, err
	}
	pkg := &TemplatePackage{Version: 1, Exported: time.Now().Unix(), App: "printbox"}
	pick := map[string]bool{}
	for _, id := range ids {
		pick[id] = true
	}
	for _, t := range list {
		if len(pick) == 0 || pick[t.ID] {
			pkg.Templates = append(pkg.Templates, t)
		}
	}
	if len(pkg.Templates) == 0 {
		return nil, fmt.Errorf("没有可导出的模板")
	}
	if withRecords {
		for _, t := range pkg.Templates {
			recs, err := s.store.ListTemplateRecords(t.ID)
			if err != nil {
				return nil, err
			}
			for _, r := range recs {
				pkg.Records = append(pkg.Records, TemplateRecordInput{
					TemplateID: t.ID, Title: r.Title, Data: r.Data, Copies: r.Copies,
				})
			}
		}
	}
	return pkg, nil
}

// ImportTemplates 导入模板包：ID 冲突时生成新 ID（不覆盖已有模板），
// 记录按「导出时的模板 ID → 新模板 ID」映射后写入。
func (s *Service) ImportTemplates(pkg *TemplatePackage, rename bool) ([]*pdf.Template, error) {
	if pkg == nil || len(pkg.Templates) == 0 {
		return nil, fmt.Errorf("文件中没有模板")
	}
	existing, err := s.TemplateList()
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	usedName := map[string]bool{}
	for _, t := range existing {
		used[t.ID] = true
		usedName[t.Name] = true
	}
	idMap := map[string]string{}
	var out []*pdf.Template
	for _, t := range pkg.Templates {
		old := t.ID
		if old == "" || used[old] {
			t.ID = "tpl_" + uuid.NewString()[:8]
		}
		used[t.ID] = true
		if rename && usedName[t.Name] {
			t.Name = uniqueName(t.Name, usedName)
		}
		usedName[t.Name] = true
		if old != "" {
			idMap[old] = t.ID
		}
		t.UpdatedAt = 0
		saved, err := s.SaveTemplate(t)
		if err != nil {
			return out, err
		}
		out = append(out, saved)
	}
	for _, r := range pkg.Records {
		tid := r.TemplateID
		if v, ok := idMap[tid]; ok {
			tid = v
		}
		if tid == "" {
			continue
		}
		if _, err := s.GetTemplate(tid); err != nil {
			continue
		}
		rec := &store.TemplateRecord{ID: "rec_" + uuid.NewString()[:8], TemplateID: tid, Title: r.Title, Data: r.Data}
		if rec.Data == nil {
			rec.Data = map[string]any{}
		}
		if rec.Title == "" {
			rec.Title = recordAutoTitle(rec.Data)
		}
		if err := s.store.SaveTemplateRecord(rec); err != nil {
			return out, err
		}
	}
	return out, nil
}

// uniqueName 生成不重复的名称：「名称(2)」「名称(3)」…
func uniqueName(name string, used map[string]bool) string {
	base := strings.TrimSuffix(name, " ")
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s(%d)", base, i)
		if !used[cand] {
			return cand
		}
	}
	return base + "(" + uuid.NewString()[:4] + ")"
}
