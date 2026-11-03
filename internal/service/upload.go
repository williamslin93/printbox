package service

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"printbox/internal/pdf"
	"printbox/internal/store"
)

// Upload 上传文件并生成 6 位取件码，返回订单（含取件码与金额）。
// paperSize/copies 由顾客选择，金额 = 单价 × 份数。
// 上传时会尝试将 Office/图片统一转为 PDF 存盘（打印时免二次转换）；
// 若为 Office 且当前镜像未装 LibreOffice，则返回明确错误。
func (s *Service) Upload(filename string, data []byte, paperSize string, copies int) (*store.Job, error) {
	return s.UploadWithIP(filename, data, paperSize, copies, "")
}

// UploadWithIP 上传文件并记录客户端 IP。
func (s *Service) UploadWithIP(filename string, data []byte, paperSize string, copies int, clientIP string) (*store.Job, error) {
	return s.UploadWithIPUrgent(filename, data, paperSize, copies, clientIP, false)
}

// UploadWithIPUrgent 上传文件，记录客户端 IP，并支持加急标记。
func (s *Service) UploadWithIPUrgent(filename string, data []byte, paperSize string, copies int, clientIP string, urgent bool) (*store.Job, error) {
	// 统一转为可打印 PDF（图片/Office 自动转换），转换结果落盘
	pdfData, converted, err := s.toPrintablePDF(filename, data)
	if err != nil {
		return nil, err
	}

	// 未发生转换（原本就是 PDF）则原样落盘，否则落盘转换后的 PDF
	if !converted {
		pdfData = data
	}
	path, err := s.saveUpload(rewritePDFName(filename), pdfData)
	if err != nil {
		return nil, err
	}
	if copies <= 0 {
		copies = 1
	}
	if paperSize == "" {
		paperSize = s.cfg.Printer.PaperSize
	}
	return s.createJob(filename, path, paperSize, copies, clientIP, urgent)
}

// createJob 生成取件码并写入订单。
func (s *Service) createJob(filename, path, paperSize string, copies int, clientIP string, urgent bool) (*store.Job, error) {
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
		Printer:   s.displayPrinterName(s.cfg.Printer.Name),
		Copies:    copies,
		PaperSize: paperSize,
		Amount:    s.priceFor(copies, paperSize, false, false),
		PayStatus: "unpaid",
		ClientIP:  clientIP,
		Urgent:    urgent,
		CreatedAt: time.Now().Unix(),
	}
	if err := s.store.CreateJob(job); err != nil {
		return nil, err
	}
	return job, nil
}

// rewritePDFName 将文件名扩展名改为 .pdf（用于转换后落盘）。
func rewritePDFName(filename string) string {
	ext := filepath.Ext(filename)
	if ext == "" {
		return filename + ".pdf"
	}
	return filename[:len(filename)-len(ext)] + ".pdf"
}

// GetByCode 按取件码查询订单。
func (s *Service) GetByCode(code string) (*store.Job, error) {
	return s.store.GetJobByCode(code)
}

// PrintByCode 凭取件码打印（取件）。
// 开启队列审核时，任务需管理员在后台「允许打印」；被拒绝的任务明确提示。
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
	if job.Status == "rejected" {
		return fmt.Errorf("该文件未通过审核，无法打印")
	}
	if s.queueReviewEnabled() && job.Status == "pending" {
		return fmt.Errorf("文件正在等待店员确认，请稍候取件")
	}

	if err := s.printJobFile(job); err != nil {
		_ = s.store.UpdateJobStatus(job.ID, "failed")
		return err
	}
	return s.store.MarkPrinted(job.ID)
}

// ConvertToPDF 图片转 PDF（对应 /upload/convert）。
func (s *Service) ConvertToPDF(data []byte) ([]byte, error) {
	return pdf.ImageToPDF(data)
}
