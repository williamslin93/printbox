// Package discovery 通过 mDNS/DNS-SD 自动发现局域网内的 IPP 打印机。
package discovery

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/grandcat/zeroconf"
)

// Printer 自动发现的打印机。
type Printer struct {
	Name     string `json:"name"`      // 服务名（如 "HP LaserJet Pro MFP"）
	Host     string `json:"host"`      // 主机名
	IP       string `json:"ip"`        // IP 地址
	Port     int    `json:"port"`      // 端口（IPP 通常 631）
	Scheme   string `json:"scheme"`    // ipp / ipps
	Queue    string `json:"queue"`     // 打印队列路径
	Model    string `json:"model"`     // 型号（TXT 记录）
	Hostname string `json:"hostname"`  // 完整主机名
}

// Discover 在局域网内发现 IPP 打印机，最多等待 timeout。
// 返回按名称排序的去重列表。
func Discover(timeout time.Duration) ([]*Printer, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, fmt.Errorf("初始化 mDNS 解析器失败: %w", err)
	}

	found := make(map[string]*Printer)

	entries := make(chan *zeroconf.ServiceEntry, 32)
	go func() {
		for entry := range entries {
			p := toPrinter(entry)
			if p == nil {
				continue
			}
			key := p.IP + ":" + itoa(p.Port)
			found[key] = p
		}
	}()

	// 同时监听 _ipp._tcp 与 _ipps._tcp
	err = resolver.Browse(ctx, "_ipp._tcp", "local.", entries)
	if err != nil {
		cancel()
		return nil, err
	}

	<-ctx.Done()

	var out []*Printer
	for _, p := range found {
		out = append(out, p)
	}
	if out == nil {
		out = []*Printer{}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// toPrinter 将 zeroconf 服务条目转换为 Printer。
func toPrinter(e *zeroconf.ServiceEntry) *Printer {
	if e == nil || len(e.AddrIPv4) == 0 && len(e.AddrIPv6) == 0 {
		return nil
	}
	p := &Printer{
		Name:     e.Instance,
		Hostname: e.HostName,
		Scheme:   "ipp",
		Port:     e.Port,
	}

	// IP 优先取 IPv4
	if len(e.AddrIPv4) > 0 {
		p.IP = e.AddrIPv4[0].String()
	} else if len(e.AddrIPv6) > 0 {
		p.IP = e.AddrIPv6[0].String()
	}

	// 解析 TXT 记录
	for _, txt := range e.Text {
		if len(txt) >= 2 && txt[0] == 0 {
			txt = txt[1:] // 跳过长度前缀（部分实现）
		}
		// 常见属性
		kv := splitTXT(txt)
		switch kv[0] {
		case "rp": // resource path / 队列
			if len(kv) > 1 {
				p.Queue = kv[1]
			}
		case "product", "ty", "model", "usb_MDL":
			if len(kv) > 1 {
				p.Model = kv[1]
			}
		case "TLS":
			if len(kv) > 1 && kv[1] == "1" {
				p.Scheme = "ipps"
			}
		}
	}
	return p
}

// splitTXT 解析 "key=value" 形式的 TXT 记录。
func splitTXT(s string) []string {
	for i := 0; i < len(s); i++ {
		if s[i] == '=' {
			return []string{s[:i], s[i+1:]}
		}
	}
	return []string{s}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := make([]byte, 0, 8)
	for n > 0 {
		buf = append([]byte{byte('0' + n%10)}, buf...)
		n /= 10
	}
	return string(buf)
}
