package pdf

import (
	_ "embed"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"unicode"

	"github.com/golang/freetype/truetype"
	"golang.org/x/image/math/fixed"
)

// ---- 单色点阵画布 + 中文字体（模板打印用）----
//
// 背景：PDF 内置 CID 字体（STSong-Light + Adobe-GB1）在 poppler/CUPS 精简构建中缺少字体包，
// 输出中文会变成乱码。为保证「任何环境都能正确打出中文」，模板打印把文字先渲染成
// 1 位深位图（PDF ImageMask），再嵌入页面：
//   - 不依赖阅读器字体，所见即所得，纯黑白；
//   - 中文字体随二进制内嵌（GB2312 子集，约 1.2MB），换机器/scratch 镜像也能出中文；
//   - 需要更高字形质量或特殊字符时，可用 OP_TEMPLATE_FONT 指定任意 TrueType 轮廓字体；
//   - CFF 轮廓的 OTF/TTC（如 Noto Sans CJK）freetype 无法解析，会自动跳过；
//   - 以上都没有时，降级为内置 5×7 点阵（ASCII 可用，中文以方框占位）。

//go:embed assets/cjk-subset.ttf
var embeddedCJKFont []byte

// fontCandidates 字体搜索路径（按优先级：优先 TrueType 轮廓的中文字体）。
var fontCandidates = []string{
	"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
	"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
	"/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf",
	"/usr/share/fonts/truetype/arphic/uming.ttc",
	"/usr/share/fonts/truetype/arphic/ukai.ttc",
	"/System/Library/Fonts/PingFang.ttc",
	"/System/Library/Fonts/STHeiti Light.ttc",
	"/Library/Fonts/Arial Unicode.ttf",
	`C:\Windows\Fonts\msyh.ttc`,
	`C:\Windows\Fonts\simhei.ttf`,
	`C:\Windows\Fonts\simsun.ttc`,
}

var (
	fontOnce sync.Once
	fontData []byte
	fontPath string
	fontErr  error
)

// ErrNoCJKFont 未找到可用中文字体（正常构建不会发生，内嵌字体兜底）。
var ErrNoCJKFont = fmt.Errorf("未找到可用的中文 TrueType 字体：请安装 fonts-wqy-microhei，或设置 OP_TEMPLATE_FONT 指向 .ttf 字体文件")

// LoadCJKFont 查找并缓存中文字体（首次调用读盘）。
//
// 优先级：OP_TEMPLATE_FONT 指定的文件 → 内嵌子集字体 → 系统候选字体。
// 内嵌字体保证任何部署环境（含 scratch 镜像）都能正确输出中文。
func LoadCJKFont() ([]byte, error) {
	fontOnce.Do(func() {
		// 1) 环境变量显式指定
		if p := os.Getenv("OP_TEMPLATE_FONT"); p != "" {
			if data, err := os.ReadFile(p); err == nil {
				if _, ok := parseTTF(data); ok {
					fontData, fontPath = data, p
					return
				}
				fontErr = fmt.Errorf("OP_TEMPLATE_FONT 指定的字体无法解析（需 TrueType 轮廓）：%s", p)
			}
		}
		// 2) 内嵌子集字体（始终可用）
		if len(embeddedCJKFont) > 0 {
			if _, ok := parseTTF(embeddedCJKFont); ok {
				fontData, fontPath = embeddedCJKFont, "embedded:cjk-subset.ttf"
				return
			}
		}
		// 3) 系统字体兜底
		for _, p := range fontCandidates {
			st, err := os.Stat(p)
			if err != nil || st.IsDir() {
				continue
			}
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			if _, ok := parseTTF(data); !ok {
				continue
			}
			fontData, fontPath = data, p
			return
		}
		if fontErr == nil {
			fontErr = ErrNoCJKFont
		}
	})
	return fontData, fontErr
}

// CJKFontPath 已加载的字体路径（未加载为空）。
func CJKFontPath() string {
	_, _ = LoadCJKFont()
	return fontPath
}

// FontAvailable 是否具备 TrueType 字体。
func FontAvailable() bool {
	_, err := LoadCJKFont()
	return err == nil
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// parseTTF 解析 TrueType 字体（TTC 依次尝试各字体面）。
func parseTTF(data []byte) (*truetype.Font, bool) {
	if len(data) < 12 {
		return nil, false
	}
	if off, ok := ttcOffset(data); ok {
		if f, err := truetype.Parse(data[off:]); err == nil && f != nil {
			return f, true
		}
		return nil, false
	}
	if f, err := truetype.Parse(data); err == nil && f != nil {
		return f, true
	}
	return nil, false
}

// FontDiagnostics 字体诊断信息（管理端展示）。
func FontDiagnostics() map[string]any {
	data, err := LoadCJKFont()
	seen := map[string]bool{}
	var searched []string
	for _, p := range fontCandidates {
		d := filepath.Dir(p)
		if !seen[d] {
			seen[d] = true
			searched = append(searched, d)
		}
	}
	sort.Strings(searched)
	info := map[string]any{
		"available": err == nil,
		"path":      fontPath,
		"size":      len(data),
		"searched":  searched,
	}
	if err != nil {
		info["error"] = err.Error()
	}
	return info
}

// ---- 单色点阵画布 ----

// Canvas 1 位深点阵画布（1=黑），坐标单位 pt，左上原点。
type Canvas struct {
	bits  []byte
	w, h  int
	scale float64 // px / pt
	font  *truetype.Font
}

// NewCanvas 按毫米尺寸与 dpi 创建白底画布。
func NewCanvas(widthMM, heightMM, dpi float64) *Canvas {
	if dpi <= 0 {
		dpi = 200
	}
	w := int(widthMM/25.4*dpi + 0.5)
	h := int(heightMM/25.4*dpi + 0.5)
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	data, _ := LoadCJKFont()
	f, _ := parseTTF(data)
	return &Canvas{bits: make([]byte, ((w+7)/8)*h), w: w, h: h, scale: dpi / 72.0, font: f}
}

// Width 宽度（px）。
func (c *Canvas) Width() int { return c.w }

// Height 高度（px）。
func (c *Canvas) Height() int { return c.h }

// RowBytes 每行字节数（行按字节对齐）。
func (c *Canvas) RowBytes() int { return (c.w + 7) / 8 }

// Bits 原始位图数据。
func (c *Canvas) Bits() []byte { return c.bits }

// HasFont 是否具备 TrueType 字体。
func (c *Canvas) HasFont() bool { return c.font != nil }

// SetPixel 置黑（越界忽略）。
func (c *Canvas) SetPixel(x, y int) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	c.bits[y*c.RowBytes()+x/8] |= 1 << (7 - uint(x%8))
}

// FillRect 填充矩形（pt）。
func (c *Canvas) FillRect(x, y, w, h float64) {
	c.fillPx(int(x*c.scale), int(y*c.scale), int(w*c.scale+0.999), int(h*c.scale+0.999))
}

// DrawLine 画直线（pt），从 (x1,y1) 到 (x2,y2)。
func (c *Canvas) DrawLine(x1, y1, x2, y2, linePt float64) {
	if linePt <= 0 {
		linePt = 0.5
	}
	lw := int(linePt*c.scale + 0.999)
	if lw < 1 {
		lw = 1
	}
	px1, py1 := int(x1*c.scale), int(y1*c.scale)
	px2, py2 := int(x2*c.scale), int(y2*c.scale)
	dx := abs(px2 - px1)
	dy := -abs(py2 - py1)
	sx, sy := 1, 1
	if px1 > px2 {
		sx = -1
	}
	if py1 > py2 {
		sy = -1
	}
	err := dx + dy
	for {
		c.fillPx(px1-lw/2, py1-lw/2, lw, lw)
		if px1 == px2 && py1 == py2 {
			break
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			px1 += sx
		}
		if e2 <= dx {
			err += dx
			py1 += sy
		}
	}
}

// StrokeEllipse 画椭圆轮廓（pt）。
func (c *Canvas) StrokeEllipse(x, y, w, h, linePt float64) {
	if linePt <= 0 {
		linePt = 0.5
	}
	lw := int(linePt*c.scale + 0.999)
	if lw < 1 {
		lw = 1
	}
	cx := (x + w/2) * c.scale
	cy := (y + h/2) * c.scale
	rx := w / 2 * c.scale
	ry := h / 2 * c.scale
	if rx <= 0 || ry <= 0 {
		return
	}
	// 中点椭圆算法，双线近似描边（内外各半宽）
	for _, rxm := range []float64{rx - float64(lw)/2, rx + float64(lw)/2} {
		for _, rym := range []float64{ry - float64(lw)/2, ry + float64(lw)/2} {
			if rxm <= 0 || rym <= 0 {
				continue
			}
			plotEllipse(c, int(cx), int(cy), int(rxm), int(rym))
		}
	}
}

// plotEllipse 中点椭圆（1px 宽轮廓）。
func plotEllipse(c *Canvas, cx, cy, rx, ry int) {
	if rx <= 0 || ry <= 0 {
		return
	}
	x, y := 0, ry
	rx2, ry2 := rx*rx, ry*ry
	twoRx2, twoRy2 := 2*rx2, 2*ry2
	p := float64(ry2) - float64(rx2)*float64(ry) + float64(rx2)/4
	for twoRy2*x <= twoRx2*y {
		c.SetPixel(cx+x, cy+y)
		c.SetPixel(cx-x, cy+y)
		c.SetPixel(cx+x, cy-y)
		c.SetPixel(cx-x, cy-y)
		x++
		if p < 0 {
			p += float64(twoRy2)*float64(x) + float64(ry2)
		} else {
			y--
			p += float64(twoRy2)*float64(x) - float64(twoRx2)*float64(y) + float64(ry2)
		}
	}
	x, y = rx, 0
	p = float64(rx2) - float64(ry2)*float64(rx) + float64(ry2)/4
	for twoRx2*y <= twoRy2*x {
		c.SetPixel(cx+x, cy+y)
		c.SetPixel(cx-x, cy+y)
		c.SetPixel(cx+x, cy-y)
		c.SetPixel(cx-x, cy-y)
		y++
		if p < 0 {
			p += float64(twoRx2)*float64(y) + float64(rx2)
		} else {
			x--
			p += float64(twoRx2)*float64(y) - float64(twoRy2)*float64(x) + float64(rx2)
		}
	}
}

// DrawImageMask 把灰度图（黑=0）阈值化写入画布，原点为左上角（pt）。
func (c *Canvas) DrawImageMask(img image.Image, xPt, yPt, wPt, hPt float64) {
	if img == nil {
		return
	}
	b := img.Bounds()
	bw, bh := b.Dx(), b.Dy()
	if bw <= 0 || bh <= 0 {
		return
	}
	x0 := int(xPt * c.scale)
	y0 := int(yPt * c.scale)
	x1 := int((xPt + wPt) * c.scale)
	y1 := int((yPt + hPt) * c.scale)
	for py := y0; py < y1; py++ {
		if py < 0 || py >= c.h {
			continue
		}
		sy := b.Min.Y + (py-y0)*bh/(y1-y0)
		if sy < 0 || sy >= b.Max.Y {
			continue
		}
		for px := x0; px < x1; px++ {
			if px < 0 || px >= c.w {
				continue
			}
			sx := b.Min.X + (px-x0)*bw/(x1-x0)
			if sx < 0 || sx >= b.Max.X {
				continue
			}
			r, _, _, _ := img.At(sx, sy).RGBA()
			if uint8(r>>8) < 128 {
				c.SetPixel(px, py)
			}
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// StrokeRect 矩形线条（pt）。
func (c *Canvas) StrokeRect(x, y, w, h, linePt float64) {
	if linePt <= 0 {
		linePt = 0.5
	}
	lw := int(linePt*c.scale + 0.999)
	if lw < 1 {
		lw = 1
	}
	x0, y0 := int(x*c.scale), int(y*c.scale)
	x1, y1 := int((x+w)*c.scale+0.999), int((y+h)*c.scale+0.999)
	c.fillPx(x0, y0, x1-x0, lw)
	c.fillPx(x0, y1-lw, x1-x0, lw)
	c.fillPx(x0, y0, lw, y1-y0)
	c.fillPx(x1-lw, y0, lw, y1-y0)
}

func (c *Canvas) fillPx(x, y, w, h int) {
	for py := y; py < y+h; py++ {
		if py < 0 || py >= c.h {
			continue
		}
		for px := x; px < x+w; px++ {
			c.SetPixel(px, py)
		}
	}
}

// DrawText 左上原点（pt）绘制文字，align: left/center/right。
func (c *Canvas) DrawText(s string, xPt, yPt, sizePt float64, align string) {
	if s == "" || sizePt <= 0 {
		return
	}
	switch align {
	case "center":
		xPt -= TextWidthPt(s, sizePt) / 2
	case "right":
		xPt -= TextWidthPt(s, sizePt)
	}
	if xPt < 0 {
		xPt = 0
	}
	if c.font != nil {
		c.drawTTF(s, xPt, yPt, sizePt)
		return
	}
	c.drawBitmap(s, xPt, yPt, sizePt)
}

// drawTTF 用 TrueType 字体渲染，阈值化后写入点阵。
// 说明：用 truetype.NewFace 的 Glyph 逐字取字形，再把遮罩 alpha >= 128 的点置黑，
// 即得到黑白（无灰阶）输出，适合发票/单据类打印。
func (c *Canvas) drawTTF(s string, xPt, yPt, sizePt float64) {
	face := truetype.NewFace(c.font, &truetype.Options{Size: sizePt, DPI: c.scale * 72})
	defer face.Close()
	x := fixed.Int26_6(int(xPt * c.scale * 64))
	baseY := fixed.Int26_6(int((yPt + sizePt*0.85) * c.scale * 64))
	prev, hasPrev := rune(-1), false
	for _, r := range s {
		if hasPrev {
			x += face.Kern(prev, r)
		}
		dr, mask, maskp, adv, ok := face.Glyph(fixed.Point26_6{X: x, Y: baseY}, r)
		if ok && !dr.Empty() {
			c.blitMask(dr, mask, maskp)
		}
		x += adv
		prev, hasPrev = r, true
	}
}

// blitMask 把字形遮罩（Alpha 图）阈值化写入点阵。
// truetype.Face 返回的遮罩是「整字形集图集」，maskp 为当前字形在图集中的起点；
// 绘制区间只有 dr 尺寸大小，从 maskp 开始取（等价于 image/draw 的 DrawMask）。
func (c *Canvas) blitMask(dr image.Rectangle, mask image.Image, maskp image.Point) {
	w, h := dr.Dx(), dr.Dy()
	for yy := 0; yy < h; yy++ {
		for xx := 0; xx < w; xx++ {
			if maskAt(mask, maskp.X+xx, maskp.Y+yy) >= 128 {
				c.SetPixel(dr.Min.X+xx, dr.Min.Y+yy)
			}
		}
	}
}

// maskAt 读取遮罩单点灰度。
func maskAt(m image.Image, x, y int) uint8 {
	r, _, _, _ := m.At(x, y).RGBA()
	return uint8(r >> 8)
}

// drawBitmap 内置 5×7 点阵渲染（ASCII），其余字符以方框占位。
func (c *Canvas) drawBitmap(s string, xPt, yPt, sizePt float64) {
	cell := sizePt * c.scale
	adv := cell * 0.6
	top := int(yPt * c.scale)
	cursor := xPt * c.scale
	for _, r := range s {
		if r == ' ' {
			cursor += adv
			continue
		}
		glyph, ok := ascii5x7[r]
		if !ok || unicode.Is(unicode.Han, r) {
			// 方框占位（宽 = 1em）
			wpx := int(cell)
			hpx := int(cell * 0.72)
			lw := int(cell*0.07 + 0.999)
			if lw < 1 {
				lw = 1
			}
			c.rectPx(int(cursor), top, wpx, hpx, lw)
			cursor += cell
			continue
		}
		hpx := cell * 0.7
		wpx := hpx * 5 / 7
		unit := hpx / 7
		if unit < 1 {
			unit = 1
		}
		for row := 0; row < 7; row++ {
			for col := 0; col < 5; col++ {
				if glyph[row]&(1<<uint(4-col)) == 0 {
					continue
				}
				x0 := int(cursor + float64(col)*unit)
				y0 := top + int(float64(row)*unit)
				c.fillPx(x0, y0, int(unit+0.999), int(unit+0.999))
			}
		}
		_ = wpx
		cursor += adv
	}
}

func (c *Canvas) rectPx(x, y, w, h, lw int) {
	c.fillPx(x, y, w, lw)
	c.fillPx(x, y+h-lw, w, lw)
	c.fillPx(x, y, lw, h)
	c.fillPx(x+w-lw, y, lw, h)
}

// ttcOffset 判断 TTC 集合，返回首个字体面偏移。
func ttcOffset(data []byte) (int, bool) {
	if string(data[:4]) != "ttcf" {
		return 0, false
	}
	n := int(be32(data[8:12]))
	if n <= 0 || n > 64 || len(data) < 12+n*4 {
		return 0, false
	}
	for i := 0; i < n; i++ {
		off := int(be32(data[12+i*4:]))
		if off > 0 && off < len(data) {
			return off, true
		}
	}
	return 0, false
}
