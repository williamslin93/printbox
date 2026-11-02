// Package pdf 提供轻量的图片→PDF 转换（纯 Go 实现，无外部依赖）。
package pdf

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/gif"
	_ "image/png"
)

// ImageToPDF 将单张图片（JPEG/PNG/GIF）转换为单页 PDF 字节。
// 策略：JPEG 直接嵌入（DCTDecode），其余格式重编码为 JPEG。
func ImageToPDF(data []byte) ([]byte, error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("解码图片失败: %w", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("图片尺寸非法: %dx%d", w, h)
	}

	jpegData := data
	if format != "jpeg" {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, fmt.Errorf("转码 JPEG 失败: %w", err)
		}
		jpegData = buf.Bytes()
	}

	return buildPDF(w, h, jpegData), nil
}

// buildPDF 手工构造最小合法 PDF（单页 + 单张 DCTDecode 图像）。
func buildPDF(w, h int, jpeg []byte) []byte {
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

	// 3: Page
	obj()
	write("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /XObject << /Im0 4 0 R >> /ProcSet [/PDF /ImageC] >> /Contents 5 0 R >>\nendobj\n", w, h)

	// 4: Image (DCTDecode)
	obj()
	write("4 0 obj\n<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n", w, h, len(jpeg))
	b.Write(jpeg)
	write("\nendstream\nendobj\n")

	// 5: Content stream
	content := fmt.Sprintf("q\n%d 0 0 %d 0 0 cm\n/Im0 Do\nQ", w, h)
	obj()
	write("5 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(content), content)

	// xref + trailer
	xrefPos := b.Len()
	write("xref\n0 %d\n", len(offsets)+1)
	write("0000000000 65535 f \n")
	for _, off := range offsets {
		write("%010d 00000 n \n", off)
	}
	write("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefPos)

	return b.Bytes()
}
