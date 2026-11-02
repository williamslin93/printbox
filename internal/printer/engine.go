// Package printer 定义打印引擎抽象与多种后端实现。
package printer

import (
	"fmt"
	"os"

	"printbox/internal/config"
	"printbox/internal/discovery"
)

// Job 表示一个待执行的打印任务。
type Job struct {
	ID          string
	FilePath    string // 磁盘上的文件路径（与 Content 二选一）
	Content     []byte // 内存中的文件内容（优先）
	PaperSize   string
	Duplex      bool
	Copies      int
	NUp         int
	Grayscale   bool
	Landscape   bool
	PrinterName string
}

// Engine 打印后端接口。
type Engine interface {
	Name() string
	Print(job Job) error
	ListPrinters() ([]string, error)
}

// New 根据配置构造打印引擎。
// 支持 file(调试) / raw(TCP 9100) / cups(宿主 CUPS) / ipp(IPP) / auto(自动发现)。
func New(cfg config.PrinterConfig) (Engine, error) {
	switch cfg.Engine {
	case "file":
		return &FileEngine{dir: "/data/out"}, nil
	case "raw":
		if cfg.RawHost == "" {
			return nil, fmt.Errorf("raw 引擎需要配置 printer.rawHost")
		}
		port := cfg.RawPort
		if port == 0 {
			port = 9100
		}
		return &RawEngine{host: cfg.RawHost, port: port}, nil
	case "cups":
		return &CUPSEngine{printerName: cfg.Name}, nil
	case "ipp":
		port := cfg.RawPort
		if port == 0 {
			port = 631
		}
		path := cfg.IPPQueue
		if path == "" {
			path = "/ipp/print"
		}
		return &IPPEngine{host: cfg.RawHost, port: port, path: path}, nil
	case "auto", "":
		return newAutoEngine()
	default:
		return &FileEngine{dir: "/data/out"}, nil
	}
}

// newAutoEngine 自动发现局域网 IPP 打印机并返回可用的打印引擎。
// 若未发现打印机，降级为 file 引擎（输出到 /data/out），服务仍可启动，
// 待打印机上线后可通过 /api/discover 手动发现。
func newAutoEngine() (Engine, error) {
	printers, err := discovery.Discover(0)
	if err != nil {
		fmt.Printf("[auto] 自动发现失败，降级为 file 引擎: %v\n", err)
		return &FileEngine{dir: "/data/out"}, nil
	}
	if len(printers) == 0 {
		fmt.Printf("[auto] 未发现 IPP 打印机，降级为 file 引擎（输出到 /data/out）。打印机上线后请调用 /api/discover。\n")
		return &FileEngine{dir: "/data/out"}, nil
	}
	p := printers[0]
	fmt.Printf("[auto] 发现打印机: %s @ %s:%d (%s)\n", p.Name, p.IP, p.Port, p.Queue)
	path := p.Queue
	if path == "" {
		path = "/ipp/print"
	}
	return &IPPEngine{host: p.IP, port: p.Port, path: path, ssl: p.Scheme == "ipps"}, nil
}

// payload 返回任务的实际字节内容。
func payload(job Job) ([]byte, error) {
	if len(job.Content) > 0 {
		return job.Content, nil
	}
	if job.FilePath != "" {
		return os.ReadFile(job.FilePath)
	}
	return nil, fmt.Errorf("任务 %s 无内容（Content 与 FilePath 均为空）", job.ID)
}
