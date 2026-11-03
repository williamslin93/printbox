package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
)

// ---- 1 位深 ImageMask PDF 构造 ----
//
// 模板打印把整页渲染成单色位图后，用 PDF 的 ImageMask + CCITTFax/Flate 编码嵌入：
//   - ImageMask 只有开/关两种状态，不占彩色通道，A4@200dpi 通常 30~120KB；
//   - 不依赖任何字体资源，任何阅读器/打印机都能正确输出；
//   - 用 Flate 压缩（标准库 compress/zlib，无外部依赖）。

// BuildMaskPDF 用单色位图（1=黑，行按字节对齐，高位在左）构造单页 PDF。
func BuildMaskPDF(wPx, hPx int, bits []byte, dpi float64) []byte {
	if dpi <= 0 {
		dpi = 200
	}
	wPt := float64(wPx) * 72 / dpi
	hPt := float64(hPx) * 72 / dpi
	rowBytes := (wPx + 7) / 8
	compressed := deflate(bits)

	var b bytes.Buffer
	var offsets []int
	obj := func() { offsets = append(offsets, b.Len()) }
	write := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	write("%%PDF-1.4\n%%\xe2\xe3\xcf\xd3\n")
	obj()
	write("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	obj()
	write("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	obj()
	write("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>\nendobj\n", wPt, hPt)
	obj()
	write("4 0 obj\n<< /Type /XObject /Subtype /Image /Width %d /Height %d /ImageMask true /BitsPerComponent 1 /Decode [1 0] /Filter /FlateDecode /Length %d >>\nstream\n", wPx, hPx, len(compressed))
	b.Write(compressed)
	write("\nendstream\nendobj\n")
	content := fmt.Sprintf("q\n%.2f 0 0 %.2f 0 0 cm\n/Im0 Do\nQ", wPt, hPt)
	obj()
	write("5 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(content), content)

	xrefPos := b.Len()
	write("xref\n0 %d\n", len(offsets)+1)
	write("0000000000 65535 f \n")
	for _, off := range offsets {
		write("%010d 00000 n \n", off)
	}
	write("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefPos)
	_ = rowBytes
	return b.Bytes()
}

// BuildMaskJPEG 把单色位图转为灰度 JPEG（预览用）。
func BuildMaskJPEG(wPx, hPx int, bits []byte) ([]byte, error) {
	rowBytes := (wPx + 7) / 8
	img := image.NewGray(image.Rect(0, 0, wPx, hPx))
	for y := 0; y < hPx; y++ {
		for x := 0; x < wPx; x++ {
			if y*rowBytes+x/8 >= len(bits) {
				continue
			}
			if bits[y*rowBytes+x/8]&(1<<(7-uint(x%8))) != 0 {
				img.SetGray(x, y, color.Gray{Y: 0})
			} else {
				img.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// deflate zlib 压缩（PDF FlateDecode）。
func deflate(data []byte) []byte {
	var out bytes.Buffer
	w, _ := zlib.NewWriterLevel(&out, zlib.BestCompression)
	_, _ = w.Write(data)
	_ = w.Close()
	return out.Bytes()
}
