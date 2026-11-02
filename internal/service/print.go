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

	// 图片自动转 PDF
	if isImage(data) {
		if data, err = pdf.ImageToPDF(data); err != nil {
			return "", err
		}
	}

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
	j := &store.Job{
		ID:        jobID,
		Filename:  filename,
		Status:    "printed",
		Printer:   printerName,
		Copies:    copies,
		PaperSize: paper,
		PayStatus: "confirmed", // 接口打印默认免费/已确认
		PayMethod: "interface",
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

// ListPrinters 返回可用打印机列表。
func (s *Service) ListPrinters() ([]string, error) {
	return s.engine.ListPrinters()
}

// DiscoverPrinters 自动发现局域网 IPP 打印机。
func (s *Service) DiscoverPrinters() ([]*discovery.Printer, error) {
	return discovery.Discover(0)
}
