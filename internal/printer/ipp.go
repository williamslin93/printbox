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
	// status-code 为 2 字节大端；0x0000~0x0002 为成功，0x0400+ 为 client-error，0x0500+ 为 server-error。
	if len(respBody) < 4 {
		return fmt.Errorf("IPP 响应异常：响应体过短（%d 字节），无法解析状态码", len(respBody))
	}
	code := uint16(respBody[2])<<8 | uint16(respBody[3])
	if code > 0x0002 {
		return fmt.Errorf("IPP 打印被拒绝: status-code=0x%04X (%s)", code, ippStatusText(code))
	}
	return nil
}

// ippStatusText 返回 IPP status-code 的可读描述（RFC 2565 / RFC 2910bis）。
func ippStatusText(code uint16) string {
	switch code {
	case 0x0000:
		return "successful-ok"
	case 0x0001:
		return "successful-ok-ignored-or-substituted-attributes"
	case 0x0002:
		return "successful-ok-conflicting-attributes"
	case 0x0400:
		return "client-error-bad-request"
	case 0x0401:
		return "client-error-forbidden"
	case 0x0402:
		return "client-error-not-authenticated"
	case 0x0403:
		return "client-error-not-authorized"
	case 0x0404:
		return "client-error-not-possible"
	case 0x0405:
		return "client-error-timeout"
	case 0x0406:
		return "client-error-not-found"
	case 0x0407:
		return "client-error-gone"
	case 0x0408:
		return "client-error-request-entity-too-large"
	case 0x0409:
		return "client-error-request-value-too-long"
	case 0x040A:
		return "client-error-document-format-not-supported"
	case 0x040B:
		return "client-error-attributes-or-values-not-supported"
	case 0x040C:
		return "client-error-uri-scheme-not-supported"
	case 0x040D:
		return "client-error-charset-not-supported"
	case 0x040E:
		return "client-error-conflicting-attributes"
	case 0x040F:
		return "client-error-compression-not-supported"
	case 0x0410:
		return "client-error-compression-error"
	case 0x0411:
		return "client-error-document-format-error"
	case 0x0412:
		return "client-error-document-access-error"
	case 0x0500:
		return "server-error-internal-error"
	case 0x0501:
		return "server-error-operation-not-supported"
	case 0x0502:
		return "server-error-service-unavailable"
	case 0x0503:
		return "server-error-version-not-supported"
	case 0x0504:
		return "server-error-device-error"
	case 0x0505:
		return "server-error-temporary-error"
	case 0x0506:
		return "server-error-not-accepting-jobs"
	case 0x0507:
		return "server-error-busy"
	case 0x0508:
		return "server-error-job-canceled"
	case 0x0509:
		return "server-error-multiple-document-jobs-not-supported"
	case 0x050A:
		return "server-error-printer-is-deactivated"
	}
	return fmt.Sprintf("unknown-status")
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

	// 1) Operation attributes（tag 0x01 组起始）
	//    value-tag 取值遵循 RFC 2565/2910bis：
	//    0x47=charset, 0x48=naturalLanguage, 0x45=uri, 0x42=nameWithoutLanguage, 0x49=mimeMediaType
	buf.WriteByte(0x01)
	writeText(0x47, "attributes-charset", "utf-8")
	writeText(0x48, "attributes-natural-language", "en")
	writeName(0x45, "printer-uri", uri)
	writeName(0x42, "requesting-user-name", "printbox")
	// document-format 是 operation attribute，类型为 mimeMediaType（0x49），
	// 不能用 0x41（textWithoutLanguage），否则打印机把 "application/pdf" 当普通文本，无法识别格式。
	writeName(0x49, "document-format", "application/pdf")

	// 2) Job attributes（tag 0x02 组起始）：copies 是 job template attribute（0x21=integer）
	buf.WriteByte(0x02)
	writeInt(0x21, "copies", int32(job.Copies))

	// end-of-attributes
	buf.WriteByte(0x03)

	// 文档数据
	buf.Write(data)

	return buf.Bytes()
}
