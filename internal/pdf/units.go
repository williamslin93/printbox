package pdf

// ---- 排版单位换算 ----
//
// 模板坐标统一用毫米（mm），PDF 与字体度量用点（pt，1pt = 1/72 英寸）。
// 文字宽度按「ASCII 半角 0.5em、全角 1em」估算，仅用于截断与对齐，不追求逐字形精确宽度。

// templateFontSize 模板文本默认字号（pt）。
const templateFontSize = 10.5

// textWidthUnits 等宽近似：ASCII 0.5em，其余（中文/全角）1em。
func textWidthUnits(s string) float64 {
	var w float64
	for _, r := range s {
		if r < 128 {
			w += 0.5
		} else {
			w += 1
		}
	}
	return w
}

// TextWidthMM 估算文本在给定字号下的宽度（mm）。
func TextWidthMM(s string, fontSize float64) float64 {
	return textWidthUnits(s) * fontSize * 25.4 / 72
}

// TextWidthPt 估算文本在给定字号下的宽度（pt）。
func TextWidthPt(s string, fontSize float64) float64 {
	return textWidthUnits(s) * fontSize
}

// MMToPt 毫米转 PDF 点。
func MMToPt(mm float64) float64 { return mm * 72 / 25.4 }

// PtToMM PDF 点转毫米。
func PtToMM(pt float64) float64 { return pt * 25.4 / 72 }
