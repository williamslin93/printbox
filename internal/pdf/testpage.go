package pdf

import (
	"bytes"
	"fmt"
)

// TestPage 生成一张打印机测试页（含 PrintBox 字样与测试说明）。
// 纯手工构造的最小合法 PDF，用标准字体绘制文本。
func TestPage() []byte {
	var b bytes.Buffer
	var offsets []int
	obj := func() { offsets = append(offsets, b.Len()) }
	write := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	write("%%PDF-1.4\n%%\xe2\xe3\xcf\xd3\n")

	// 1: Catalog
	obj()
	write("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")

	// 2: Pages
	obj()
	write("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")

	// 3: Page (A4)
	obj()
	write("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R /F2 5 0 R >> >> /Contents 6 0 R >>\nendobj\n")

	// 4: Helvetica
	obj()
	write("4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n")

	// 5: Helvetica-Bold
	obj()
	write("5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold >>\nendobj\n")

	// 6: Content stream
	content := "BT\n" +
		"/F2 28 Tf\n72 770 Td\n(PrintBox Test Page) Tj\n" +
		"0 -40 Td\n/F1 14 Tf\n(This is a test page to verify printer connectivity.) Tj\n" +
		"0 -24 Td\n(If you can read this, the printer is working correctly.) Tj\n" +
		"0 -48 Td\n/F2 16 Tf\n(PrintBox) Tj\n" +
		"ET\n"
	obj()
	write("6 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(content), content)

	xrefPos := b.Len()
	write("xref\n0 %d\n", len(offsets)+1)
	write("0000000000 65535 f \n")
	for _, off := range offsets {
		write("%010d 00000 n \n", off)
	}
	write("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefPos)

	return b.Bytes()
}
