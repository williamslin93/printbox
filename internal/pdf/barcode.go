package pdf

import (
	"errors"
	"fmt"
	"image"
	"image/color"
)

// ---- CODE128 条码编码与位图生成 ----
//
// 为什么要自己实现：镜像里没有条码依赖（go.mod 无 barcode/code128），
// 而模板打印的「条码」字段此前落到 default 分支只画文本，打印出来是一串数字、扫不出来。
// 这里实现 CODE128（子集 B 覆盖可打印 ASCII，子集 C 压缩偶数位纯数字），
// 直接产出位图交给 Canvas.DrawImageMask，与二维码共用同一条栅格渲染链路。

// code128Patterns 为 CODE128 的 107 个码字图案（值 0~106），
// 每个图案由 6 个元素宽度组成（停止符为 7 个），元素宽以字符 '0'~'4' 表示模块数。
// 除停止符（合计 13 模块）外，其余码字均合计 11 模块 —— 该不变式由单测保证。
var code128Patterns = [107]string{
	"212222", "222122", "222221", "121223", "121322", "131222", "122213", "122312",
	"132212", "221213", "221312", "231212", "112232", "122132", "122231", "113222",
	"123122", "123221", "223211", "221132", "221231", "213212", "223112", "312131",
	"311222", "321122", "321221", "312212", "322112", "322211", "212123", "212321",
	"232121", "111323", "131123", "131321", "112313", "132113", "132311", "211313",
	"231113", "231311", "112133", "112331", "132131", "113123", "113321", "133121",
	"313121", "211331", "231131", "213113", "213311", "213131", "311123", "311321",
	"331121", "312113", "312311", "332111", "314111", "221411", "431111", "111224",
	"111422", "121124", "121421", "141122", "141221", "112214", "112412", "122114",
	"122411", "142112", "142211", "241211", "221114", "413111", "241112", "134111",
	"111242", "121142", "121241", "114212", "124112", "124211", "411212", "421112",
	"421211", "212141", "214121", "412121", "111143", "111341", "131141", "114113",
	"114311", "411113", "411311", "113141", "114131", "311141", "411131", "211412",
	"211214", "211232", "2331112",
}

const (
	code128StartB = 104
	code128StartC = 105
	code128Stop   = 106
	// code128Quiet 为左右静区模块数（标准要求 ≥10）
	code128Quiet = 10
)

// Code128Symbols 把文本编码为 CODE128 码字序列（含起始符、校验符、终止符）。
//
// 规则：纯数字且长度 ≥4 且为偶数 → 子集 C（每码字两位数字，条码更短）；
// 其余情况用子集 B（ASCII 32~126）。
func Code128Symbols(s string) ([]int, error) {
	if s == "" {
		return nil, errors.New("条码内容为空")
	}
	if digitsOnly(s) && len(s) >= 4 && len(s)%2 == 0 {
		out := []int{code128StartC}
		for i := 0; i < len(s); i += 2 {
			out = append(out, int(s[i]-'0')*10+int(s[i+1]-'0'))
		}
		return append(out, code128Checksum(out), code128Stop), nil
	}
	out := []int{code128StartB}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 32 || c > 126 {
			return nil, fmt.Errorf("条码内容包含不支持的字符（仅支持 ASCII 可见字符）")
		}
		out = append(out, int(c)-32)
	}
	return append(out, code128Checksum(out), code128Stop), nil
}

// code128Checksum 计算校验码字：起始符权重 1，其余按位序号加权后对 103 取模。
func code128Checksum(syms []int) int {
	sum := syms[0]
	for i := 1; i < len(syms); i++ {
		sum += syms[i] * i
	}
	return sum % 103
}

// Code128Image 生成条码位图（白底黑条，含左右静区），尺寸为像素。
func Code128Image(s string, widthPx, heightPx int) (image.Image, error) {
	syms, err := Code128Symbols(s)
	if err != nil {
		return nil, err
	}
	if widthPx < 8 || heightPx < 8 {
		return nil, errors.New("条码尺寸过小")
	}
	modules := code128Quiet * 2
	for _, v := range syms {
		for _, ch := range code128Patterns[v] {
			modules += int(ch - '0')
		}
	}
	unit := float64(widthPx) / float64(modules)
	if unit < 0.5 { // 模块过窄会糊成一片，按最小可读宽度放宽画布
		unit = 0.5
		widthPx = int(float64(modules) * unit)
	}

	img := image.NewRGBA(image.Rect(0, 0, widthPx, heightPx))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = 0xff
		img.Pix[i+1] = 0xff
		img.Pix[i+2] = 0xff
		img.Pix[i+3] = 0xff
	}
	black := color.RGBA{A: 0xff}
	fill := func(x0, x1 float64) {
		xa, xb := int(x0+0.5), int(x1+0.5)
		if xb > widthPx {
			xb = widthPx
		}
		for x := xa; x < xb; x++ {
			for y := 0; y < heightPx; y++ {
				img.SetRGBA(x, y, black)
			}
		}
	}
	x := float64(code128Quiet) * unit
	for _, v := range syms {
		bar := true
		for _, ch := range code128Patterns[v] {
			w := float64(ch-'0') * unit
			if bar {
				fill(x, x+w)
			}
			x += w
			bar = !bar
		}
	}
	return img, nil
}

// Code128Valid 判断内容能否编码（供 UI 提示，不产图）。
func Code128Valid(s string) bool {
	_, err := Code128Symbols(s)
	return err == nil
}

func digitsOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
