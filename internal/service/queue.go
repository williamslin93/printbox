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

// ---- 打印队列管理 ----
// 任务状态机：pending（待打印/待审核）→ printed（已打印）/ rejected（已拒绝）/ failed（打印失败）
// 开启 queue_review 后，顾客扫码上传的任务需管理员「允许打印」；关闭则顾客自行取件打印。

// QueueList 队列/日志列表（管理端），可按支付状态与打印状态过滤。
func (s *Service) QueueList(payStatus, status string) ([]*store.Job, error) {
	return s.store.ListJobs(payStatus, status, 500)
}

// ApproveJob 允许打印：立即执行该任务。
func (s *Service) ApproveJob(id string) error {
	job, err := s.store.GetJob(id)
	if err != nil {
		return err
	}
	if job == nil {
		return fmt.Errorf("任务不存在")
	}
	if job.Status == "printed" {
		return fmt.Errorf("该任务已打印")
	}
	// 店主在后台点「允许打印」属人工放行，等同强制放行；未付款时留痕便于事后对账
	if !paySettled(job.PayStatus) {
		note := job.Remark
		if note != "" {
			note += "；"
		}
		note += "店员允许打印（未付款）"
		_ = s.store.SetRemark(job.ID, note)
	}
	if err := s.printJobFile(job); err != nil {
		_ = s.store.UpdateJobStatus(job.ID, "failed")
		return err
	}
	return s.store.MarkPrinted(job.ID)
}

// RejectJob 拒绝打印。
func (s *Service) RejectJob(id string) error {
	job, err := s.store.GetJob(id)
	if err != nil {
		return err
	}
	if job == nil {
		return fmt.Errorf("任务不存在")
	}
	if job.Status == "printed" {
		return fmt.Errorf("该任务已打印，无法拒绝")
	}
	return s.store.UpdateJobStatus(job.ID, "rejected")
}

// UpdateJobPrice 后台改价：修改订单金额（分）。
func (s *Service) UpdateJobPrice(id string, amount int) error {
	job, err := s.store.GetJob(id)
	if err != nil {
		return err
	}
	if job == nil {
		return fmt.Errorf("任务不存在")
	}
	if job.Status == "printed" {
		return fmt.Errorf("该任务已打印，无法改价")
	}
	if amount < 0 {
		return fmt.Errorf("金额不能为负")
	}
	return s.store.UpdateJobAmount(id, amount)
}

// SetJobUrgent 设置订单加急标记。
func (s *Service) SetJobUrgent(id string, urgent bool) error {
	job, err := s.store.GetJob(id)
	if err != nil {
		return err
	}
	if job == nil {
		return fmt.Errorf("任务不存在")
	}
	return s.store.SetUrgent(id, urgent)
}

// UrgentPendingCount 统计「待处理且店主尚未看到」的加急单数量。
func (s *Service) UrgentPendingCount() (int, error) {
	list, err := s.store.ListJobs("", "pending", 500)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, j := range list {
		if j.Urgent && !j.UrgentSeen {
			n++
		}
	}
	return n, nil
}

// AckUrgent 标记加急提醒已送达（店主打开后台后调用）。
func (s *Service) AckUrgent(ids []string) error {
	if len(ids) == 0 {
		list, err := s.store.ListJobs("", "pending", 500)
		if err != nil {
			return err
		}
		for _, j := range list {
			if j.Urgent && !j.UrgentSeen {
				if err := s.store.MarkUrgentSeen(j.ID); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, id := range ids {
		if err := s.store.MarkUrgentSeen(id); err != nil {
			return err
		}
	}
	return nil
}

// printJobFile 读取任务文件并送打印机（图片补转 PDF）。
func (s *Service) printJobFile(job *store.Job) error {
	data, err := os.ReadFile(job.FilePath)
	if err != nil {
		return fmt.Errorf("读取文件失败: %w", err)
	}
	if isImage(data) {
		if data, err = pdf.ImageToPDF(data); err != nil {
			return err
		}
	}
	printerName := job.Printer
	if printerName == "" {
		printerName = s.cfg.Printer.Name
	}
	return s.engine.Print(printer.Job{
		ID:          job.ID,
		Content:     data,
		PaperSize:   job.PaperSize,
		Copies:      job.Copies,
		PrinterName: printerName,
	})
}

// queueReviewEnabled 是否开启队列审核。
func (s *Service) queueReviewEnabled() bool {
	v, _ := s.store.GetSetting("queue_review")
	return v == "on"
}

// ---- 队列/内部通道相关设置 ----

type QueueSettings struct {
	QueueReview  bool   `json:"queue_review"`  // 顾客上传需管理员允许后打印
	InternalCode string `json:"internal_code"` // 内部通道码（/in/<code>）
}

// GetQueueSettings 读取设置（内部通道码不存在则生成）。
func (s *Service) GetQueueSettings() (*QueueSettings, error) {
	qs := &QueueSettings{}
	code, _ := s.store.GetSetting("internal_code")
	if code == "" {
		code = genNumeric(8)
		if err := s.store.SetSetting("internal_code", code); err != nil {
			return nil, err
		}
	}
	qs.InternalCode = code
	qs.QueueReview = s.queueReviewEnabled()
	return qs, nil
}

// SaveQueueSettings 保存队列设置。
func (s *Service) SaveQueueSettings(qs *QueueSettings) error {
	v := "off"
	if qs.QueueReview {
		v = "on"
	}
	if err := s.store.SetSetting("queue_review", v); err != nil {
		return err
	}
	if qs.InternalCode != "" {
		return s.store.SetSetting("internal_code", qs.InternalCode)
	}
	return nil
}

// ResetInternalCode 重置内部通道码。
func (s *Service) ResetInternalCode() (string, error) {
	code := genNumeric(8)
	if err := s.store.SetSetting("internal_code", code); err != nil {
		return "", err
	}
	return code, nil
}

// ---- 内部扫码通道（免付款，直接打印）----

// InternalUpload 内部通道上传：校验通道码后立即打印，免支付免审核。
// 打印失败时任务保留为 pending，可在队列里「允许打印」重试。
func (s *Service) InternalUpload(code, filename string, data []byte, paperSize string, copies int, printerName string) (*store.Job, error) {
	saved, _ := s.store.GetSetting("internal_code")
	if saved == "" || code != saved {
		return nil, fmt.Errorf("内部通道码无效")
	}

	pdfData, converted, err := s.toPrintablePDF(filename, data)
	if err != nil {
		return nil, err
	}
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
	if printerName == "" {
		printerName = s.cfg.Printer.Name
	}

	job := &store.Job{
		ID:        uuid.NewString(),
		Code:      genNumeric(6),
		Filename:  filename,
		FilePath:  path,
		Status:    "pending",
		Printer:   s.displayPrinterName(printerName),
		Copies:    copies,
		PaperSize: paperSize,
		Amount:    0,
		PayStatus: "confirmed",
		PayMethod: "internal",
		CreatedAt: time.Now().Unix(),
	}
	if err := s.store.CreateJob(job); err != nil {
		return nil, err
	}
	if err := s.printJobFile(job); err != nil {
		_ = s.store.UpdateJobStatus(job.ID, "failed")
		return job, fmt.Errorf("发送打印失败: %w（可在管理后台队列中重试）", err)
	}
	_ = s.store.MarkPrinted(job.ID)
	job.Status = "printed"
	return job, nil
}
