package service

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"printbox/internal/store"
)

// AirPrinter 隔空打印分享中的一台打印机及其可选纸张。
type AirPrinter struct {
	Name      string   `json:"name"`
	PaperSize []string `json:"paper_size"`
}

// AirShare 隔空打印分享（复刻原版 AirStruct）。
type AirShare struct {
	Code        string       `json:"code"`
	Name        string       `json:"name"`         // 分享名称（默认「隔空打印」）
	Printer     string       `json:"printer"`      // 兼容字段：单台打印机名
	PrinterList []AirPrinter `json:"printer_list"` // 多打印机 + 各自纸张

	Password  string `json:"password"`   // 验证口令
	StatusPin bool   `json:"status_pin"` // 口令开关

	MaxTimes  int `json:"max_times"`  // 总打印次数上限（0=不限）
	UsedTimes int `json:"used_times"` // 已打印次数
	DayLimit  int `json:"day_limit"`  // 每日次数上限（0=不限）
	DayUsed   int `json:"day_used"`   // 今日已打印
	DayDate   string `json:"day_date"` // 今日日期（跨天重置 DayUsed）

	ExpireAt  int64 `json:"expire_at"`  // 过期时间（Unix 秒，0=永久）
	CreatedAt int64 `json:"created_at"` // 创建时间
	Enabled   bool  `json:"enabled"`    // 是否启用（原版 status）
	Audit     bool  `json:"audit"`      // 打印审核：开启后上传需管理员允许

	Formats []string `json:"formats"` // 允许的文件格式（扩展名）

	// 打印参数开关（对应原版 optionalParameter）
	StatusCopies    bool `json:"status_copies"`
	StatusLayout    bool `json:"status_layout"`
	StatusDuplex    bool `json:"status_duplex"`
	StatusPageRange bool `json:"status_page_range"`
	StatusColor     bool `json:"status_color"`

	// 默认打印参数
	Copies    int    `json:"copies"`
	Landscape bool   `json:"landscape"`
	Duplex    bool   `json:"duplex"`
	Color     bool   `json:"color"`
	PageRange string `json:"page_range"`
	PaperSize string `json:"paper_size"`

	// 趋势：日期 -> 次数（供详情页趋势图）
	Trend map[string]int `json:"trend,omitempty"`
}

// AirPage 分页结果。
type AirPage struct {
	List  []*AirShare `json:"list"`
	Page  int         `json:"page"`
	Limit int         `json:"limit"`
	Pages int         `json:"pages"`
	Total int         `json:"total"`
}

// AirTrend 趋势数据点。
type AirTrend struct {
	Date string `json:"date"`
	Air  int    `json:"air"`
}

const airPrefix = "share_"

// CreateShare 创建隔空打印分享。
func (s *Service) CreateShare(req *AirShare) (*AirShare, error) {
	now := time.Now()
	sh := &AirShare{
		Code:        genNumeric(8),
		Name:        req.Name,
		Printer:     req.Printer,
		PrinterList: req.PrinterList,
		Password:    req.Password,
		StatusPin:   req.StatusPin,
		MaxTimes:    req.MaxTimes,
		DayLimit:    req.DayLimit,
		ExpireAt:    req.ExpireAt,
		CreatedAt:   now.Unix(),
		Enabled:     true,
		Audit:       req.Audit,
		Formats:     req.Formats,

		StatusCopies:    req.StatusCopies,
		StatusLayout:    req.StatusLayout,
		StatusDuplex:    req.StatusDuplex,
		StatusPageRange: req.StatusPageRange,
		StatusColor:     req.StatusColor,

		Copies:    req.Copies,
		Landscape: req.Landscape,
		Duplex:    req.Duplex,
		Color:     req.Color,
		PageRange: req.PageRange,
		PaperSize: req.PaperSize,

		Trend: map[string]int{},
	}
	if sh.Name == "" {
		sh.Name = "隔空打印"
	}
	if sh.PrinterList == nil {
		sh.PrinterList = []AirPrinter{}
	}
	if sh.Formats == nil {
		sh.Formats = defaultAirFormats()
	}
	if sh.Copies <= 0 {
		sh.Copies = 1
	}
	if err := s.saveShare(sh); err != nil {
		return nil, err
	}
	return sh, nil
}

// EditShare 编辑分享（保留 code / used / trend / created_at）。
func (s *Service) EditShare(code string, req *AirShare) (*AirShare, error) {
	old, err := s.GetShare(code)
	if err != nil {
		return nil, err
	}
	if old == nil {
		return nil, fmt.Errorf("分享不存在")
	}
	old.Name = req.Name
	old.Printer = req.Printer
	old.PrinterList = req.PrinterList
	old.Password = req.Password
	old.StatusPin = req.StatusPin
	old.MaxTimes = req.MaxTimes
	old.DayLimit = req.DayLimit
	old.ExpireAt = req.ExpireAt
	old.Audit = req.Audit
	old.Formats = req.Formats

	old.StatusCopies = req.StatusCopies
	old.StatusLayout = req.StatusLayout
	old.StatusDuplex = req.StatusDuplex
	old.StatusPageRange = req.StatusPageRange
	old.StatusColor = req.StatusColor

	old.Copies = req.Copies
	old.Landscape = req.Landscape
	old.Duplex = req.Duplex
	old.Color = req.Color
	old.PageRange = req.PageRange
	old.PaperSize = req.PaperSize

	if old.Name == "" {
		old.Name = "隔空打印"
	}
	if old.PrinterList == nil {
		old.PrinterList = []AirPrinter{}
	}
	if old.Formats == nil || len(old.Formats) == 0 {
		old.Formats = defaultAirFormats()
	}
	if old.Copies <= 0 {
		old.Copies = 1
	}
	if old.Trend == nil {
		old.Trend = map[string]int{}
	}
	if err := s.saveShare(old); err != nil {
		return nil, err
	}
	return old, nil
}

// GetShare 查询分享（保留口令，供后端校验；对外列表/详情需自行清空 password）。
func (s *Service) GetShare(code string) (*AirShare, error) {
	var sh AirShare
	if err := s.store.GetJSONSetting(airPrefix+code, &sh); err != nil {
		return nil, err
	}
	if sh.Code == "" {
		return nil, fmt.Errorf("分享不存在")
	}
	return &sh, nil
}

// ListShares 分页列出分享（keyword 匹配名称或 code）。
func (s *Service) ListShares(page, limit int, keyword string) (*AirPage, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 12
	}
	all, err := s.allShares()
	if err != nil {
		return nil, err
	}
	filtered := make([]*AirShare, 0, len(all))
	for _, sh := range all {
		if keyword != "" && !strings.Contains(sh.Name, keyword) && !strings.Contains(sh.Code, keyword) {
			continue
		}
		sh.Password = ""
		filtered = append(filtered, sh)
	}
	total := len(filtered)
	pages := (total + limit - 1) / limit
	if pages < 1 {
		pages = 1
	}
	start := (page - 1) * limit
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	return &AirPage{
		List:  filtered[start:end],
		Page:  page,
		Limit: limit,
		Pages: pages,
		Total: total,
	}, nil
}

// DeleteShare 删除单个分享。
func (s *Service) DeleteShare(code string) error {
	return s.store.DeleteSetting(airPrefix + code)
}

// RemoveShares 批量删除分享。
func (s *Service) RemoveShares(codes []string) error {
	for _, code := range codes {
		if err := s.store.DeleteSetting(airPrefix + code); err != nil {
			return err
		}
	}
	return nil
}

// StatusShare 启用/禁用分享。
func (s *Service) StatusShare(code string, enabled bool) error {
	sh, err := s.GetShare(code)
	if err != nil {
		return err
	}
	if sh == nil {
		return fmt.Errorf("分享不存在")
	}
	sh.Enabled = enabled
	return s.saveShare(sh)
}

// TrendShare 返回指定日期范围内每天的隔空打印次数。
func (s *Service) TrendShare(code, start, end string) ([]AirTrend, error) {
	sh, err := s.GetShare(code)
	if err != nil {
		return nil, err
	}
	if sh == nil {
		return nil, fmt.Errorf("分享不存在")
	}
	startDate, _ := time.Parse("2006-01-02", start)
	endDate, _ := time.Parse("2006-01-02", end)
	if startDate.IsZero() || endDate.IsZero() || endDate.Before(startDate) {
		now := time.Now()
		endDate = now
		startDate = now.AddDate(0, 0, -6)
	}
	out := []AirTrend{}
	for d := startDate; !d.After(endDate); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		out = append(out, AirTrend{Date: key, Air: sh.Trend[key]})
	}
	return out, nil
}

// AirUploadOpts 上传时的打印参数（来自上传页）。
type AirUploadOpts struct {
	Copies    int    `json:"copies"`
	Landscape bool   `json:"landscape"`
	Duplex    bool   `json:"duplex"`
	Color     bool   `json:"color"`
	PageRange string `json:"page_range"`
	PaperSize string `json:"paper_size"`
	Printer   string `json:"printer"`
}

// AirUpload 通过分享码上传并打印（支持审核、口令、次数、格式校验）。
func (s *Service) AirUpload(code, password string, data []byte, filename string, opts *AirUploadOpts) (*store.Job, error) {
	sh, err := s.GetShare(code)
	if err != nil {
		return nil, err
	}
	if sh == nil {
		return nil, fmt.Errorf("分享不存在")
	}
	if !sh.Enabled {
		return nil, fmt.Errorf("分享已停用")
	}
	if sh.StatusPin && (sh.Password == "" || sh.Password != password) {
		return nil, fmt.Errorf("口令错误")
	}
	if sh.ExpireAt > 0 && time.Now().Unix() > sh.ExpireAt {
		return nil, fmt.Errorf("分享已过期")
	}
	if sh.MaxTimes > 0 && sh.UsedTimes >= sh.MaxTimes {
		return nil, fmt.Errorf("已达打印次数上限")
	}
	// 每日次数限制（跨天自动重置）
	today := time.Now().Format("2006-01-02")
	if sh.DayDate != today {
		sh.DayDate = today
		sh.DayUsed = 0
	}
	if sh.DayLimit > 0 && sh.DayUsed >= sh.DayLimit {
		return nil, fmt.Errorf("已达今日打印次数上限")
	}
	// 文件格式校验（按扩展名，无扩展名按内容判断）
	if len(sh.Formats) > 0 {
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
		if ext == "" {
			switch {
			case isPDF(data):
				ext = "pdf"
			case isImage(data):
				ext = "png"
			}
		}
		if !containsStr(sh.Formats, ext) {
			return nil, fmt.Errorf("不支持的文件格式：.%s", ext)
		}
	}

	// 合并打印参数
	if opts == nil {
		opts = &AirUploadOpts{}
	}
	copies := opts.Copies
	if copies <= 0 {
		copies = sh.Copies
	}
	if copies <= 0 {
		copies = 1
	}
	paperSize := opts.PaperSize
	if paperSize == "" {
		paperSize = sh.PaperSize
	}
	if paperSize == "" {
		paperSize = s.cfg.Printer.PaperSize
	}
	printerName := opts.Printer
	if printerName == "" {
		printerName = sh.Printer
	}
	if printerName == "" {
		printerName = s.cfg.Printer.Name
	}
	duplex := opts.Duplex || sh.Duplex
	landscape := opts.Landscape || sh.Landscape
	color := opts.Color || sh.Color

	// 转 PDF
	pdfData, converted, err := s.toPrintablePDF(filename, data)
	if err != nil {
		return nil, err
	}
	if !converted {
		pdfData = data
	}
	// 页面范围/灰度在 printJobFile 中处理
	_ = color

	path, err := s.saveUpload(rewritePDFName(filename), pdfData)
	if err != nil {
		return nil, err
	}

	jobID := uuid.NewString()
	now := time.Now().Unix()
	job := &store.Job{
		ID:        jobID,
		Code:      code, // 记录分享码，便于趋势/审计
		Filename:  filename,
		FilePath:  path,
		Status:    "pending",
		Printer:   s.displayPrinterName(printerName),
		Copies:    copies,
		PaperSize: paperSize,
		Color:     color,
		Duplex:    duplex,
		Landscape: landscape,
		PayStatus: "confirmed",
		PayMethod: "air",
		CreatedAt: now,
	}
	if err := s.store.CreateJob(job); err != nil {
		return nil, err
	}

	// 审核开启：仅入队，不打印，等待管理员允许
	if sh.Audit {
		job.Status = "pending"
	} else {
		if err := s.printJobFile(job); err != nil {
			_ = s.store.UpdateJobStatus(job.ID, "failed")
			return job, fmt.Errorf("发送打印失败: %w（可在管理后台队列中重试）", err)
		}
		_ = s.store.MarkPrinted(job.ID)
		job.Status = "printed"
	}

	// 更新计数与趋势
	sh.UsedTimes++
	sh.DayUsed++
	sh.DayDate = today
	if sh.Trend == nil {
		sh.Trend = map[string]int{}
	}
	sh.Trend[today]++
	if err := s.saveShare(sh); err != nil {
		return job, err
	}
	return job, nil
}

// ---- 内部辅助 ----

func (s *Service) saveShare(sh *AirShare) error {
	return s.store.SetJSONSetting(airPrefix+sh.Code, sh)
}

func (s *Service) allShares() ([]*AirShare, error) {
	m, err := s.store.ListSettingsByPrefix(airPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]*AirShare, 0, len(m))
	for _, v := range m {
		sh := &AirShare{}
		if err := json.Unmarshal([]byte(v), sh); err != nil || sh.Code == "" {
			continue
		}
		out = append(out, sh)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

func defaultAirFormats() []string {
	return []string{"pdf", "jpg", "jpeg", "png", "gif", "webp", "bmp", "doc", "docx", "ppt", "pptx", "xls", "xlsx"}
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}
