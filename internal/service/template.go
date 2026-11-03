package service

import (
	"fmt"
	"os"
	"sort"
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
	return s.store.SetJSONSetting("templates", out)
}

// CreatePresetTemplates 首次使用时生成常用纸张的初始模板（幂等）。
func (s *Service) CreatePresetTemplates() ([]*pdf.Template, error) {
	list, err := s.TemplateList()
	if err != nil {
		return nil, err
	}
	if len(list) > 0 {
		return list, nil
	}
	for _, paper := range []string{"A4", "6寸"} {
		t := pdf.DefaultTemplate(paper)
		t.UpdatedAt = time.Now().UnixMilli()
		if _, err := s.SaveTemplate(t); err != nil {
			return nil, err
		}
	}
	return s.TemplateList()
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

// TemplatePreview 生成模板预览图（JPEG），供后台画布展示。
func (s *Service) TemplatePreview(t *pdf.Template, data map[string]any, maxWidth int) ([]byte, error) {
	return pdf.BuildTemplatePreviewJPEG(pdf.NormalizeTemplate(t), data, maxWidth)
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
	res := &TemplatePrintResult{JobID: jobID, Filename: filename, Pages: 1, Raster: raster}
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
