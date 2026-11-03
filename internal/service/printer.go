package service

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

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

// displayPrinterName 把打印机标识（IP/主机名/名称/URI）解析为可读的型号名，
// 用于打印队列/统计/下拉展示，避免直接显示 IP。
func (s *Service) displayPrinterName(name string) string {
	if name == "" {
		return name
	}
	ps, err := s.store.ListPrinters()
	if err != nil {
		return name
	}
	for _, p := range ps {
		if name == p.IP || name == p.Host || name == p.Name || name == p.ID {
			return printerLabel(p)
		}
		// 匹配 URI 形式（如 http://192.168.0.71:631/ipp/print、raw://192.168.0.71:9100）
		if (p.IP != "" && strings.Contains(name, p.IP)) || (p.Host != "" && strings.Contains(name, p.Host)) {
			return printerLabel(p)
		}
	}
	return name
}

// printerLabel 返回打印机可读标签：型号优先，其次名称，最后 IP。
func printerLabel(p *store.Printer) string {
	if p.Model != "" {
		return p.Model
	}
	if p.Name != "" {
		return p.Name
	}
	if p.IP != "" {
		return p.IP
	}
	return p.Host
}

// PrinterStatus 单台打印机在线状态。
type PrinterStatus struct {
	ID     string `json:"id"`
	Online bool   `json:"online"`
	State  string `json:"state"` // online / offline
}

// PrinterStatuses 并发探测已保存打印机的在线状态（TCP 连通性）。
func (s *Service) PrinterStatuses() []*PrinterStatus {
	ps, _ := s.store.ListPrinters()
	out := make([]*PrinterStatus, 0, len(ps))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range ps {
		wg.Add(1)
		go func(p *store.Printer) {
			defer wg.Done()
			online := probeHost(p.IP, p.Port)
			state := "offline"
			if online {
				state = "online"
			}
			mu.Lock()
			out = append(out, &PrinterStatus{ID: p.ID, Online: online, State: state})
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func probeHost(ip string, port int) bool {
	if ip == "" {
		return false
	}
	if port <= 0 {
		port = 631
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", ip, port), 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// SaveDiscoveredPrinter 把自动发现的打印机保存到管理列表（去重 upsert）。
func (s *Service) SaveDiscoveredPrinter(p *discovery.Printer) error {
	sp := &store.Printer{
		ID:      p.Name + "@" + p.IP,
		Name:    p.Name,
		Host:    p.Host,
		IP:      p.IP,
		Port:    p.Port,
		Scheme:  p.Scheme,
		Queue:   p.Queue,
		Model:   p.Model,
		Enabled: true,
	}
	return s.store.UpsertPrinter(sp)
}
