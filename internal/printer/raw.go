package printer

import (
	"fmt"
	"net"
	"time"
)

// RawEngine 通过 TCP 9100（RAW 协议）直发打印内容。
// 适用于支持 9100 端口的网络打印机（热敏、标签、办公机普遍支持）。
type RawEngine struct {
	host string
	port int
}

func (e *RawEngine) Name() string { return "raw" }

func (e *RawEngine) Print(job Job) error {
	data, err := payload(job)
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(e.host, fmt.Sprintf("%d", e.port))
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return fmt.Errorf("连接打印机 %s 失败: %w", addr, err)
	}
	defer conn.Close()

	if _, err := conn.Write(data); err != nil {
		return fmt.Errorf("发送数据到 %s 失败: %w", addr, err)
	}
	return nil
}

func (e *RawEngine) ListPrinters() ([]string, error) {
	return []string{fmt.Sprintf("raw://%s:%d", e.host, e.port)}, nil
}
