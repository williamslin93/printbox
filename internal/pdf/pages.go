package pdf

import (
	"regexp"
	"strconv"
)

var (
	pageTypeRe = regexp.MustCompile(`(?i)/Type\s*/Page\s`)
	countRe    = regexp.MustCompile(`(?i)/Count\s+(\d+)`)
)

// CountPages 统计 PDF 页数。非 PDF（图片等）返回 1。
// 优先数页面对象 /Type /Page；为 0 时回退到页树 /Count。
func CountPages(data []byte) int {
	if len(data) < 5 || string(data[:5]) != "%PDF-" {
		return 1 // 图片/其它按 1 页计
	}
	if n := len(pageTypeRe.FindAll(data, -1)); n > 0 {
		return n
	}
	if m := countRe.FindSubmatch(data); m != nil {
		if n, err := strconv.Atoi(string(m[1])); err == nil && n > 0 {
			return n
		}
	}
	return 1
}
