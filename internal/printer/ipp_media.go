package printer

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// PaperInfo 打印机支持的一张纸（PWG self-describing media 解析结果）。
type PaperInfo struct {
	Name   string  `json:"name"`   // 系统纸张名称（如 iso_a4_210x297mm / A4）
	Width  float64 `json:"width"`  // 宽 mm
	Height float64 `json:"height"` // 高 mm（0=不确定，如卷纸）
}

// NewIPPEngine 导出构造（供 service 层查询打印机能力用）。
func NewIPPEngine(host string, port int, path string, ssl bool) *IPPEngine {
	return &IPPEngine{host: host, port: port, path: path, ssl: ssl}
}

// GetPapers 查询打印机支持的纸张列表（Get-Printer-Attributes，解析 media-supported）。
// 失败时返回错误，调用方可回退到内置纸张表。
func (e *IPPEngine) GetPapers() ([]PaperInfo, error) {
	body := buildGetPrinterAttributesRequest(e.uri())
	req, err := http.NewRequest("POST", e.uri(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/ipp")
	req.Header.Set("User-Agent", "PrintBox/0.1")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("查询打印机属性失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("查询打印机属性: HTTP %d", resp.StatusCode)
	}
	if len(respBody) < 4 {
		return nil, fmt.Errorf("打印机属性响应异常")
	}
	code := uint16(respBody[2])<<8 | uint16(respBody[3])
	if code > 0x0002 {
		return nil, fmt.Errorf("查询打印机属性: status-code=0x%04X (%s)", code, ippStatusText(code))
	}
	return parseMediaSupported(respBody[8:]), nil
}

// buildGetPrinterAttributesRequest 构造 Get-Printer-Attributes (0x000B) 请求。
func buildGetPrinterAttributesRequest(uri string) []byte {
	var buf bytes.Buffer
	// version 2.0 + op 0x000B + request-id 1
	buf.Write([]byte{0x02, 0x00, 0x00, 0x0B, 0x00, 0x00, 0x00, 0x01})
	write := func(tag byte, name, value string) {
		buf.WriteByte(tag)
		buf.Write([]byte{0x00, byte(len(name))})
		buf.WriteString(name)
		buf.Write([]byte{0x00, byte(len(value))})
		buf.WriteString(value)
	}
	buf.WriteByte(0x01) // operation attributes
	write(0x47, "attributes-charset", "utf-8")
	write(0x48, "attributes-natural-language", "en")
	write(0x45, "printer-uri", uri)
	// requested-attributes 只取 media 相关，减少响应体积
	write(0x44, "requested-attributes", "media-supported")
	buf.WriteByte(0x03) // end-of-attributes（无文档数据）
	return buf.Bytes()
}

// parseMediaSupported 从 IPP 响应属性区解析 media-supported 关键字列表。
// 属性编码：tag(1) + name-len(2) + name + value-len(2) + value；附加值 name-len=0。
func parseMediaSupported(body []byte) []PaperInfo {
	var kws []string
	for i := 0; i+5 <= len(body); {
		tag := body[i]
		if tag == 0x03 { // end-of-attributes
			break
		}
		i++
		if i+2 > len(body) {
			break
		}
		nameLen := int(body[i])<<8 | int(body[i+1])
		i += 2
		if i+nameLen > len(body) {
			break
		}
		name := string(body[i : i+nameLen])
		i += nameLen
		if i+2 > len(body) {
			break
		}
		valLen := int(body[i])<<8 | int(body[i+1])
		i += 2
		if i+valLen > len(body) {
			break
		}
		val := string(body[i : i+valLen])
		i += valLen
		if name == "media-supported" && tag == 0x44 { // keyword
			kws = append(kws, val)
		}
	}
	return parsePWGMediaNames(kws)
}

// parsePWGMediaNames 解析 PWG self-describing media name 列表（PWG 5101.1）。
// 格式：<prefix>_<name>_<width>x<height><unit>，如 iso_a4_210x297mm、na_index-4x6_4x6in。
// 无尺寸的纯关键字（如 "a4"）用标准映射表补尺寸。
func parsePWGMediaNames(kws []string) []PaperInfo {
	seen := map[string]bool{}
	out := make([]PaperInfo, 0, len(kws))
	for _, kw := range kws {
		p := parsePWGMediaName(kw)
		if p == nil || seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		out = append(out, *p)
	}
	return out
}

// parsePWGMediaName 解析单个 PWG media 名。
func parsePWGMediaName(kw string) *PaperInfo {
	if kw == "" {
		return nil
	}
	// 形如 xxx_xxx_WxH<unit>
	idx := strings.LastIndex(kw, "_")
	var sizePart, name string
	if idx >= 0 && strings.ContainsAny(kw[idx+1:], "xX") && parseDim(kw[idx+1:]) != nil {
		sizePart = kw[idx+1:]
		name = kw[:idx]
		// name 里可能还带前缀（iso_a4 / na_letter / om_xxx），取最后一段作为展示名更好
		if j := strings.LastIndex(name, "_"); j >= 0 && !hasDigit(name[j+1:]) {
			name = name[j+1:]
		}
	} else {
		// 纯关键字（a4 / na_letter 等），查标准表
		name = kw
		if j := strings.LastIndex(name, "_"); j >= 0 {
			name = name[j+1:]
		}
		if w, h, ok := standardMediaSize(name); ok {
			return &PaperInfo{Name: kw, Width: w, Height: h}
		}
		return nil // 无尺寸信息的跳过
	}
	wh := parseDim(sizePart)
	if wh == nil {
		return nil
	}
	return &PaperInfo{Name: kw, Width: wh[0], Height: wh[1]}
}

// parseDim 解析 "210x297mm" / "8.5x11in" / "210x297tenths-of-mm" 等，返回 mm 尺寸。
func parseDim(s string) []float64 {
	units := []struct {
		suffix  string
		factor  float64 // 1 unit = ? mm
	}{
		{"tenths-of-mm", 0.1},
		{"hundredths-of-inches", 0.254},
		{"thousandths-of-inches", 0.0254},
		{"thou", 0.0254},
		{"microns", 0.001},
		{"dots", 0}, // 无固定换算，跳过
		{"mm", 1},
		{"in", 25.4},
		{"cm", 10},
	}
	for _, u := range units {
		if !strings.HasSuffix(s, u.suffix) || u.factor == 0 {
			continue
		}
		nums := strings.TrimSuffix(s, u.suffix)
		parts := strings.FieldsFunc(nums, func(r rune) bool { return r == 'x' || r == 'X' })
		if len(parts) != 2 {
			continue
		}
		w, err1 := strconv.ParseFloat(parts[0], 64)
		h, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 != nil || err2 != nil {
			continue
		}
		return []float64{round1(w * u.factor), round1(h * u.factor)}
	}
	return nil
}

func hasDigit(s string) bool { return strings.ContainsAny(s, "0123456789") }
func round1(v float64) float64 { return float64(int(v*10+0.5)) / 10 }

// standardMediaSize 常见无尺寸关键字的标准尺寸（mm）。
func standardMediaSize(name string) (float64, float64, bool) {
	switch strings.ToLower(name) {
	case "a3": return 297, 420, true
	case "a4": return 210, 297, true
	case "a5": return 148, 210, true
	case "a6": return 105, 148, true
	case "b5", "iso-b5", "jis-b5": return 176, 250, true
	case "b6", "iso-b6", "jis-b6": return 125, 176, true
	case "letter", "na_letter": return 215.9, 279.4, true
	case "legal", "na_legal": return 215.9, 355.6, true
	case "na_index-4x6", "4x6", "om_4x6": return 101.6, 152.4, true
	case "na_index-5x8": return 127, 203.2, true
	case "photo_l", "l": return 89, 127, true
	case "photo_2l", "2l": return 127, 178, true
	case "postcard", "na_index-card", "jp_postcard": return 100, 148, true
	}
	return 0, 0, false
}
