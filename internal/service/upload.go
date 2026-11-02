package service

import (
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"

	"printbox/internal/pdf"
	"printbox/internal/printer"
	"printbox/internal/store"
)

// Upload 上传文件并生成 6 位取件码，返回订单（含取件码与金额）。
// paperSize/copies 由顾客选择，金额 = 单价 × 份数。
func (s *Service) Upload(filename string, data []byte, paperSize string, copies int) (*store.Job, error) {
	path, err := s.saveUpload(filename, data)
	if err != nil {
		return nil, err
	}
	if copies <= 0 {
		copies = 1
	}
	if paperSize == "" {
		paperSize = s.cfg.Printer.PaperSize
	}

	// 生成唯一取件码
	code := genNumeric(6)
	for {
		existing, _ := s.store.GetJobByCode(code)
		if existing == nil {
			break
		}
		code = genNumeric(6)
	}

	job := &store.Job{
		ID:        uuid.NewString(),
		Code:      code,
		Filename:  filename,
		FilePath:  path,
		Status:    "pending",
		Printer:   s.cfg.Printer.Name,
		Copies:    copies,
		PaperSize: paperSize,
		Amount:    s.priceFor(copies),
		PayStatus: "unpaid",
		CreatedAt: time.Now().Unix(),
	}
	if err := s.store.CreateJob(job); err != nil {
		return nil, err
	}
	return job, nil
}

// GetByCode 按取件码查询订单。
func (s *Service) GetByCode(code string) (*store.Job, error) {
	return s.store.GetJobByCode(code)
}

// PrintByCode 凭取件码打印（取件）。
func (s *Service) PrintByCode(code string) error {
	job, err := s.store.GetJobByCode(code)
	if err != nil {
		return err
	}
	if job == nil {
		return fmt.Errorf("取件码无效")
	}
	if job.Status == "printed" {
		return fmt.Errorf("该取件码已打印")
	}

	data, err := os.ReadFile(job.FilePath)
	if err != nil {
		return fmt.Errorf("读取文件失败: %w", err)
	}
	if isImage(data) {
		if data, err = pdf.ImageToPDF(data); err != nil {
			return err
		}
	}

	pjob := printer.Job{
		ID:          job.ID,
		Content:     data,
		PaperSize:   job.PaperSize,
		Copies:      job.Copies,
		PrinterName: s.cfg.Printer.Name,
	}
	if err := s.engine.Print(pjob); err != nil {
		return err
	}
	return s.store.MarkPrinted(job.ID)
}

// ConvertToPDF 图片转 PDF（对应 /upload/convert）。
func (s *Service) ConvertToPDF(data []byte) ([]byte, error) {
	return pdf.ImageToPDF(data)
}
