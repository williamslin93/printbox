package service

import (
	"encoding/base64"
	"fmt"
	"time"

	"github.com/google/uuid"

	"printbox/internal/pdf"
	"printbox/internal/printer"
	"printbox/internal/store"
)

// ---- 计价打印：打印机器卡片 + 拖拽文件自动计价（复刻原版「快速打印计价」） ----

// ListPriceMachines 返回计价打印机器列表。
func (s *Service) ListPriceMachines() ([]*store.PriceMachine, error) {
	return s.store.PriceMachines()
}

// SavePriceMachines 保存计价打印机器列表（含新增/编辑/删除/排序）。
func (s *Service) SavePriceMachines(list []*store.PriceMachine) error {
	for _, m := range list {
		if m == nil {
			continue
		}
		if m.Name == "" {
			return fmt.Errorf("机器名称不能为空")
		}
		if m.Price <= 0 {
			return fmt.Errorf("机器单价必须大于 0")
		}
		if m.ID == "" {
			m.ID = "pm" + genNumeric(6)
		}
	}
	return s.store.SavePriceMachines(list)
}

// ListPriceRecords 返回计价打印记录（倒序）。
func (s *Service) ListPriceRecords() ([]*store.PriceRecord, error) {
	list, err := s.store.PriceRecords()
	if err != nil {
		return nil, err
	}
	// 已按插入顺序，倒序展示
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list, nil
}

// PricedPrintRequest 计价打印请求。
type PricedPrintRequest struct {
	MachineID string `json:"machine_id"`
	Base64    string `json:"base64"`
	Filename  string `json:"filename"`
	Copies    int    `json:"copies"`
}

// PricedPrint 按机器单价计价并打印，返回计价记录。
func (s *Service) PricedPrint(req PricedPrintRequest) (*store.PriceRecord, error) {
	if req.MachineID == "" || req.Base64 == "" {
		return nil, fmt.Errorf("缺少机器或文件")
	}
	machines, err := s.store.PriceMachines()
	if err != nil {
		return nil, err
	}
	var machine *store.PriceMachine
	for _, m := range machines {
		if m.ID == req.MachineID {
			machine = m
			break
		}
	}
	if machine == nil {
		return nil, fmt.Errorf("机器不存在")
	}

	data, err := base64.StdEncoding.DecodeString(req.Base64)
	if err != nil {
		return nil, fmt.Errorf("文件解析失败: %w", err)
	}
	filename := req.Filename
	if filename == "" {
		filename = "print.pdf"
	}

	// 统一转可打印 PDF 后统计页数
	pdfData, _, err := s.toPrintablePDF(filename, data)
	if err != nil {
		return nil, err
	}
	pagesCount := pdf.CountPages(pdfData)

	copies := req.Copies
	if copies <= 0 {
		copies = 1
	}
	pages := pagesCount * copies // 计费页数 = 文档页数 × 份数
	amount := machine.Price * float64(pages)

	// 落盘（用于记录/下载）
	path, err := s.saveUpload(rewritePDFName(filename), pdfData)
	if err != nil {
		return nil, err
	}

	printerName := machine.Printer
	if printerName == "" {
		printerName = s.cfg.Printer.Name
	}
	pjob := printer.Job{
		ID:          uuid.NewString(),
		Content:     pdfData,
		PaperSize:   machine.PaperSize,
		Copies:      copies,
		Duplex:      machine.Duplex == 1,
		Grayscale:   machine.Color != 1,
		Landscape:   machine.Layout == 1,
		PrinterName: printerName,
	}
	if err := s.engine.Print(pjob); err != nil {
		return nil, err
	}

	rec := &store.PriceRecord{
		ID:         uuid.NewString(),
		Filename:   filename,
		FilePath:   path,
		PagesCount: pagesCount,
		Pages:      pages,
		Price:      machine.Price,
		Amount:     amount,
		Printer:    s.displayPrinterName(printerName),
		PaperSize:  machine.PaperSize,
		Copies:     copies,
		Layout:     machine.Layout,
		Color:      machine.Color,
		Duplex:     machine.Duplex,
		CreatedAt:  time.Now().Unix(),
	}
	records, _ := s.store.PriceRecords()
	records = append(records, rec)
	if err := s.store.SavePriceRecords(records); err != nil {
		return rec, err
	}
	return rec, nil
}
