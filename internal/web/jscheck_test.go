package web

import (
	"os"
	"strings"
	"testing"
)

// 开发期脚本抽取：把内联 <script> 提取成 .js 供 node --check / 浏览器调试。
func TestExtractScripts(t *testing.T) {
	dir := os.Getenv("EXTRACT_DIR")
	if dir == "" {
		t.Skip("EXTRACT_DIR 未设置")
	}
	for _, name := range []string{"admin.html", "customer.html", "air.html", "internal.html"} {
		b, err := Asset(name)
		if err != nil {
			t.Fatal(err)
		}
		html := string(b)
		var js strings.Builder
		rest := html
		for {
			i := strings.Index(rest, "<script")
			if i < 0 {
				break
			}
			j := strings.Index(rest[i:], ">")
			if j < 0 {
				break
			}
			tag := rest[i : i+j+1]
			body := rest[i+j+1:]
			k := strings.Index(body, "</script>")
			if k < 0 {
				break
			}
			if !strings.Contains(tag, "src=") {
				js.WriteString(body[:k])
				js.WriteString("\n;\n")
			}
			rest = body[k+9:]
		}
		_ = os.WriteFile(dir+"/"+strings.TrimSuffix(name, ".html")+".js", []byte(js.String()), 0o644)
	}
}
