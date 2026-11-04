package pdf

import (
	"reflect"
	"testing"
)

// TestCode128PatternTable 校验码表不变式：
// 除停止符外的码字均为 11 模块、停止符 13 模块；每个图案为 6（停止符 7）个元素。
// 码表是手写常量，任何一位输错都会破坏这两条不变式。
func TestCode128PatternTable(t *testing.T) {
	for v, pat := range code128Patterns {
		sum := 0
		for _, ch := range pat {
			if ch < '0' || ch > '4' {
				t.Fatalf("码字 %d 的图案 %q 含非法字符", v, pat)
			}
			sum += int(ch - '0')
		}
		if v == code128Stop {
			if len(pat) != 7 || sum != 13 {
				t.Errorf("停止符应为 7 元素 13 模块，实际 %d 元素 %d 模块", len(pat), sum)
			}
			continue
		}
		if len(pat) != 6 {
			t.Errorf("码字 %d 应为 6 个元素，实际 %d", v, len(pat))
		}
		if sum != 11 {
			t.Errorf("码字 %d 应为 11 模块，实际 %d（%s）", v, sum, pat)
		}
	}
}

// TestCode128Symbols 校验编码：子集 C 压缩数字对、子集 B 取值、校验位。
func TestCode128Symbols(t *testing.T) {
	// 子集 C："123456" → Start C(105) + 12 + 34 + 56 + 校验 + Stop
	// 校验 = (105 + 12*1 + 34*2 + 56*3) mod 103 = 353 mod 103 = 44
	got, err := Code128Symbols("123456")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{105, 12, 34, 56, 44, 106}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("子集 C 编码错误：got %v want %v", got, want)
	}

	// 子集 B："AB" → Start B(104) + 33 + 34 + 校验 + Stop
	// 校验 = (104 + 33*1 + 34*2) mod 103 = 205 mod 103 = 102
	got, err = Code128Symbols("AB")
	if err != nil {
		t.Fatal(err)
	}
	want = []int{104, 33, 34, 102, 106}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("子集 B 编码错误：got %v want %v", got, want)
	}

	// 奇数位数字走子集 B（不能整对编码）
	if _, err := Code128Symbols("12345"); err != nil {
		t.Fatalf("奇数位数字应可编码: %v", err)
	}
	// 中文不支持，应报错而不是画出乱码
	if _, err := Code128Symbols("单号"); err == nil {
		t.Fatal("非 ASCII 内容应返回错误")
	}
	if _, err := Code128Symbols(""); err == nil {
		t.Fatal("空内容应返回错误")
	}
}

// TestCode128Image 校验位图尺寸与黑白分布（有黑条、四角为白）。
func TestCode128Image(t *testing.T) {
	img, err := Code128Image("PB20261104001", 240, 60)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if b.Dx() < 200 || b.Dy() != 60 {
		t.Fatalf("位图尺寸异常: %dx%d", b.Dx(), b.Dy())
	}
	black := 0
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, _, _, _ := img.At(x, y).RGBA()
			if r>>8 < 128 {
				black++
			}
		}
	}
	if black == 0 {
		t.Fatal("位图没有黑条")
	}
	if black > b.Dx()*b.Dy()*9/10 {
		t.Fatal("黑条占比过高，疑似整片涂黑")
	}
	// 静区：左右各 10 模块应留白
	if r, _, _, _ := img.At(0, 0).RGBA(); r>>8 < 128 {
		t.Fatal("左上角应留白（静区）")
	}
}
