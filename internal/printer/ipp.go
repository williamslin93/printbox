package printer

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"
)

// IPPEngine 通过标准 IPP 协议（RFC 2910）打印，适用于自动发现的 IPP 打印机。
// 采用 IPP over HTTP POST，无需 CUPS 客户端。
type IPPEngine struct {
	host string
	port int
	path string
	ssl  bool
}

func (e *IPPEngine) Name() string { return "ipp" }

func (e *IPPEngine) uri() string {
	scheme := "http"
	if e.ssl {
		scheme = "https"
	}
	path := e.path
	if path == "" {
		path = "/ipp/print"
	}
	if path[0] != '/' {
		path = "/" + path // 归一化：确保队列路径以 / 开头，避免拼成 "631ipp/print"
	}
	return fmt.Sprintf("%s://%s:%d%s", scheme, e.host, e.port, path)
}

func (e *IPPEngine) Print(job Job) error {
	data, err := payload(job)
	if err != nil {
		return err
	}

	body := buildPrintJobRequest(e.uri(), data, job)

	req, err := http.NewRequest("POST", e.uri(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/ipp")
	req.Header.Set("User-Agent", "PrintBox/0.1")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("IPP 打印请求失败: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("IPP 返回错误: HTTP %d, body=%x", resp.StatusCode, respBody)
	}
	// IPP 响应体：version(2) + status-code(2) + request-id(4)
	// status-code 高字节为 0x00 表示 successful-ok
	if len(respBody) >= 4 && respBody[2] != 0x00 {
		return fmt.Errorf("IPP 打印失败: status-code=0x%02x%02x", respBody[2], respBody[3])
	}
	return nil
}

func (e *IPPEngine) ListPrinters() ([]string, error) {
	return []string{e.uri()}, nil
}

// buildPrintJobRequest 手工构造 IPP Print-Job 请求。
// 报文结构：version(2) + operation-id(2) + request-id(4) + 属性组 + end-of-attributes(0x03) + 文档数据
func buildPrintJobRequest(uri string, data []byte, job Job) []byte {
	var buf bytes.Buffer

	// 版本 2.0 (0x0200) + operation-id Print-Job (0x0002) + request-id 1
	buf.Write([]byte{0x02, 0x00, 0x00, 0x02, 0x00, 0x00, 0x00, 0x01})

	// 属性编码：tag(1) + name-len(2) + name + value-len(2) + value
	writeText := func(tag byte, name, value string) {
		buf.WriteByte(tag)
		buf.Write([]byte{0x00, byte(len(name))})
		buf.WriteString(name)
		buf.Write([]byte{0x00, byte(len(value))})
		buf.WriteString(value)
	}
	writeName := func(tag byte, name, value string) {
		buf.WriteByte(tag)
		buf.Write([]byte{0x00, byte(len(name))})
		buf.WriteString(name)
		buf.Write([]byte{0x00, byte(len(value))})
		buf.WriteString(value)
	}
	writeInt := func(tag byte, name string, value int32) {
		buf.WriteByte(tag)
		buf.Write([]byte{0x00, byte(len(name))})
		buf.WriteString(name)
		buf.Write([]byte{0x00, 0x04})
		buf.Write([]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)})
	}

	// 1) Operation attributes（tag 0x01 组起始，0x42=charset, 0x44=uri, 0x48=natural-language, 0x4b=keyword）
	buf.WriteByte(0x01)
	writeText(0x47, "attributes-charset", "utf-8")
	writeText(0x48, "attributes-natural-language", "en")
	writeName(0x45, "printer-uri", uri)
	writeName(0x42, "requesting-user-name", "printbox")
	writeInt(0x21, "copies", int32(job.Copies))

	// 2) Job attributes（tag 0x02 组起始）
	buf.WriteByte(0x02)
	writeName(0x41, "document-format", "application/pdf")

	// end-of-attributes
	buf.WriteByte(0x03)

	// 文档数据
	buf.Write(data)

	return buf.Bytes()
}
