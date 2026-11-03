package printer

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// 解析 IPP Print-Job 请求的属性，返回 (组tag, value-tag, 属性名, 属性值)。
// 用于验证请求构造是否符合 RFC 2565/2910bis。
func parseIPPAttributes(t *testing.T, req []byte) []struct {
	group byte
	tag   byte
	name  string
	value []byte
} {
	t.Helper()
	// 头部：version(2) + operation-id(2) + request-id(4)
	if len(req) < 8 {
		t.Fatalf("请求过短: %d 字节", len(req))
	}
	pos := 8
	var out []struct {
		group byte
		tag   byte
		name  string
		value []byte
	}
	currentGroup := byte(0)
	for pos < len(req) {
		b := req[pos]
		if b == 0x03 { // end-of-attributes
			break
		}
		if b == 0x01 || b == 0x02 { // group tag
			currentGroup = b
			pos++
			continue
		}
		// 属性：tag(1) + name-len(2) + name + value-len(2) + value
		if pos+1 >= len(req) {
			t.Fatalf("属性解析越界")
		}
		tag := b
		pos++
		if pos+2 > len(req) {
			t.Fatalf("name-len 越界")
		}
		nameLen := int(binary.BigEndian.Uint16(req[pos : pos+2]))
		pos += 2
		if pos+nameLen > len(req) {
			t.Fatalf("name 越界")
		}
		name := string(req[pos : pos+nameLen])
		pos += nameLen
		if pos+2 > len(req) {
			t.Fatalf("value-len 越界")
		}
		valLen := int(binary.BigEndian.Uint16(req[pos : pos+2]))
		pos += 2
		if pos+valLen > len(req) {
			t.Fatalf("value 越界")
		}
		value := req[pos : pos+valLen]
		pos += valLen
		out = append(out, struct {
			group byte
			tag   byte
			name  string
			value []byte
		}{currentGroup, tag, name, value})
	}
	return out
}

func TestBuildPrintJobRequestAttributes(t *testing.T) {
	job := Job{ID: "test", Copies: 3}
	req := buildPrintJobRequest("http://10.0.0.5:631/ipp/print", []byte("%PDF-fake"), job)

	// 头部校验
	if !bytes.Equal(req[:2], []byte{0x02, 0x00}) {
		t.Fatalf("版本错误: %x", req[:2])
	}
	if !bytes.Equal(req[2:4], []byte{0x00, 0x02}) {
		t.Fatalf("operation-id 应为 Print-Job(0x0002): %x", req[2:4])
	}

	attrs := parseIPPAttributes(t, req)
	want := map[string]struct {
		group byte
		tag   byte
		value string
	}{
		"attributes-charset":           {0x01, 0x47, "utf-8"},
		"attributes-natural-language":  {0x01, 0x48, "en"},
		"printer-uri":                  {0x01, 0x45, "http://10.0.0.5:631/ipp/print"},
		"requesting-user-name":         {0x01, 0x42, "printbox"},
		"document-format":              {0x01, 0x49, "application/pdf"}, // 必须在 operation 组，且 tag 为 mimeMediaType(0x49)
		"copies":                       {0x02, 0x21, ""},                 // 必须在 job 组，且 tag 为 integer(0x21)
	}
	found := map[string]bool{}
	for _, a := range attrs {
		w, ok := want[a.name]
		if !ok {
			t.Fatalf("出现未知属性: %q", a.name)
		}
		found[a.name] = true
		if a.group != w.group {
			t.Errorf("属性 %q 组错误：got 0x%02x, want 0x%02x", a.name, a.group, w.group)
		}
		if a.tag != w.tag {
			t.Errorf("属性 %q value-tag 错误：got 0x%02x, want 0x%02x", a.name, a.tag, w.tag)
		}
		if w.value != "" && string(a.value) != w.value {
			t.Errorf("属性 %q 值错误：got %q, want %q", a.name, a.value, w.value)
		}
		if a.name == "copies" {
			if len(a.value) != 4 {
				t.Errorf("copies 应为 4 字节 integer，got %d 字节", len(a.value))
			} else if int32(binary.BigEndian.Uint32(a.value)) != 3 {
				t.Errorf("copies 值错误: %v", a.value)
			}
		}
	}
	for name := range want {
		if !found[name] {
			t.Errorf("缺少属性: %q", name)
		}
	}
}

func TestIppStatusText(t *testing.T) {
	if ippStatusText(0x040A) != "client-error-document-format-not-supported" {
		t.Errorf("0x040A 描述错误: %s", ippStatusText(0x040A))
	}
	if ippStatusText(0x0000) != "successful-ok" {
		t.Errorf("0x0000 描述错误: %s", ippStatusText(0x0000))
	}
	if ippStatusText(0x0503) != "server-error-version-not-supported" {
		t.Errorf("0x0503 描述错误: %s", ippStatusText(0x0503))
	}
}
