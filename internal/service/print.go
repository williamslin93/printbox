package service

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"printbox/internal/discovery"
	"printbox/internal/pdf"
	"printbox/internal/printer"
	"printbox/internal/store"
)

// PrintRequest 对应官方 /print 接口参数（协议兼容）。
type PrintRequest struct {
	SecretKey string `json:"secret_key"`
	Printer   string `json:"printer"`
	PaperSize string `json:"paper_size"`
	Copies    int    `json:"copies"`
	URL       string `json:"url"`
	Base64    string `json:"base64"`
	FileID    string `json:"file_id"`
	Grayscale bool   `json:"grayscale"`
	Duplex    bool   `json:"duplex"`
	Landscape bool   `json:"landscape"`
	NUp       int    `json:"nup"`
	// 扩展：计价打印（本机打印场景，按份数×单价计费，计入账单）
	Price     bool   `json:"price"`
	PayMethod string `json:"pay_method"` // 覆盖记录方式，默认 interface
}

// Print 执行打印任务，返回任务 ID。
func (s *Service) Print(req PrintRequest) (string, error) {
	if !s.auth(req.SecretKey) {
		return "", fmt.Errorf("secret_key 校验失败")
	}

	data, filename, err := s.resolveContent(req)
	if err != nil {
		return "", err
	}

	// 统一转为可打印 PDF（图片/Office 自动转换）
	if data, _, err = s.toPrintablePDF(filename, data); err != nil {
		return "", err
	}
	// 页数要在转成 PDF 之后取，计费口径与自助通道保持一致（单价 × 页数 × 份数）
	pages := pdf.CountPages(data)

	copies := req.Copies
	if copies <= 0 {
		copies = 1
	}
	paper := req.PaperSize
	if paper == "" {
		paper = s.cfg.Printer.PaperSize
	}
	printerName := req.Printer
	if printerName == "" {
		printerName = s.cfg.Printer.Name
	}

	jobID := uuid.NewString()
	pjob := printer.Job{
		ID:          jobID,
		Content:     data,
		PaperSize:   paper,
		Copies:      copies,
		Duplex:      req.Duplex || s.cfg.Printer.Duplex,
		Grayscale:   req.Grayscale || s.cfg.Printer.Grayscale,
		Landscape:   req.Landscape || s.cfg.Printer.Landscape,
		NUp:         req.NUp,
		PrinterName: printerName,
	}
	if err := s.engine.Print(pjob); err != nil {
		return "", err
	}

	now := time.Now().Unix()
	payMethod := req.PayMethod
	if payMethod == "" {
		payMethod = "interface"
	}
	amount := 0
	if req.Price {
		amount = s.priceForPages(pages, copies, paper, !(req.Grayscale || s.cfg.Printer.Grayscale), req.Duplex || s.cfg.Printer.Duplex)
		payMethod = "cash"
	}
	j := &store.Job{
		ID:        jobID,
		Filename:  filename,
		Status:    "printed",
		Printer:   s.displayPrinterName(printerName),
		Pages:     pages,
		Copies:    copies,
		PaperSize: paper,
		Amount:    amount,
		PayStatus: "confirmed",
		PayMethod: payMethod,
		Color:     !(req.Grayscale || s.cfg.Printer.Grayscale),
		Duplex:    req.Duplex || s.cfg.Printer.Duplex,
		Landscape: req.Landscape || s.cfg.Printer.Landscape,
		CreatedAt: now,
		PrintedAt: now,
	}
	if err := s.store.CreateJob(j); err != nil {
		return jobID, err
	}
	return jobID, nil
}

// resolveContent 解析打印内容来源：base64 > url > file_id。
func (s *Service) resolveContent(req PrintRequest) ([]byte, string, error) {
	if req.Base64 != "" {
		data, err := base64.StdEncoding.DecodeString(req.Base64)
		return data, "base64.pdf", err
	}
	if req.URL != "" {
		resp, err := http.Get(req.URL)
		if err != nil {
			return nil, "", fmt.Errorf("下载文件失败: %w", err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 100<<20))
		return data, filepath.Base(req.URL), err
	}
	if req.FileID != "" {
		j, err := s.store.GetJob(req.FileID)
		if err != nil {
			return nil, "", err
		}
		if j == nil || j.FilePath == "" {
			return nil, "", fmt.Errorf("文件不存在: %s", req.FileID)
		}
		data, err := os.ReadFile(j.FilePath)
		return data, j.Filename, err
	}
	return nil, "", fmt.Errorf("缺少打印内容（url/base64/file_id 三选一）")
}

// ListPrinters 返回可用打印机列表（字符串标识）。
func (s *Service) ListPrinters() ([]string, error) {
	return s.engine.ListPrinters()
}

// PrinterOption 打印机下拉选项：value 为真实标识（URI/名称），label 为可读型号名。
type PrinterOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ListPrinterOptions 返回带型号名的打印机下拉选项（用于前端显示型号而非 IP）。
func (s *Service) ListPrinterOptions() ([]PrinterOption, error) {
	names, err := s.engine.ListPrinters()
	if err != nil {
		return nil, err
	}
	out := make([]PrinterOption, 0, len(names))
	for _, n := range names {
		out = append(out, PrinterOption{Value: n, Label: s.displayPrinterName(n)})
	}
	return out, nil
}

// DiscoverPrinters 自动发现局域网 IPP 打印机。
func (s *Service) DiscoverPrinters() ([]*discovery.Printer, error) {
	return discovery.Discover(0)
}
