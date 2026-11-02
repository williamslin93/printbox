package service

import (
	"fmt"

	"printbox/internal/discovery"
	"printbox/internal/store"
)

// ListManagedPrinters 返回已保存的打印机列表。
func (s *Service) ListManagedPrinters() ([]*store.Printer, error) {
	return s.store.ListPrinters()
}

// SavePrinter 保存（新增或更新）一台打印机。
func (s *Service) SavePrinter(p *store.Printer) error {
	if p.Name == "" {
		return fmt.Errorf("打印机名称不能为空")
	}
	if p.Port == 0 {
		p.Port = 631
	}
	if p.Scheme == "" {
		p.Scheme = "ipp"
	}
	return s.store.UpsertPrinter(p)
}

// SetPrinterEnabled 启用/禁用打印机。
func (s *Service) SetPrinterEnabled(id string, enabled bool) error {
	return s.store.SetPrinterEnabled(id, enabled)
}

// DeletePrinter 删除打印机。
func (s *Service) DeletePrinter(id string) error {
	return s.store.DeletePrinter(id)
}

// SaveDiscoveredPrinter 把自动发现的打印机保存到管理列表（去重 upsert）。
func (s *Service) SaveDiscoveredPrinter(p *discovery.Printer) error {
	sp := &store.Printer{
		ID:     p.Name + "@" + p.IP,
		Name:   p.Name,
		Host:   p.Host,
		IP:     p.IP,
		Port:   p.Port,
		Scheme: p.Scheme,
		Queue:  p.Queue,
		Model:  p.Model,
		Enabled: true,
	}
	return s.store.UpsertPrinter(sp)
}