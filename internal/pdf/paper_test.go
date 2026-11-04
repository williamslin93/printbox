package pdf

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestPaperSizesMatchFrontend 锁定前后端纸张规格一致。
//
// 纸张规格在两端各有一份实现（前端下拉 / 后端打印映射），历史上已经漂移过
// （前端只认 7 种，后端多了 4 寸/5 寸/8 寸）。这里直接解析前端清单逐项比对，
// 任一端单独改动都会让本测试失败。
func TestPaperSizesMatchFrontend(t *testing.T) {
	b, err := os.ReadFile("../web/admin.html")
	if err != nil {
		t.Fatalf("读取 admin.html 失败: %v", err)
	}
	s := string(b)
	i := strings.Index(s, "/* PAPERS_BEGIN")
	j := strings.Index(s, "/* PAPERS_END */")
	if i < 0 || j <= i {
		t.Fatal("admin.html 缺少 PAPERS_BEGIN / PAPERS_END 标记")
	}
	block := s[i:j]

	re := regexp.MustCompile(`n:'([^']+)',\s*w:([0-9.]+),\s*h:([0-9.]+)`)
	ms := re.FindAllStringSubmatch(block, -1)
	if len(ms) < 20 {
		t.Fatalf("解析到的纸张规格只有 %d 项，疑似标记或格式被改坏", len(ms))
	}

	seen := map[string]bool{}
	for _, m := range ms {
		name := m[1]
		wantW, _ := strconv.ParseFloat(m[2], 64)
		wantH, _ := strconv.ParseFloat(m[3], 64)
		if seen[name] {
			t.Errorf("纸张规格重复定义: %s", name)
		}
		seen[name] = true

		gotW, gotH := PaperSizeMM(name)
		if math.Abs(gotW-wantW) > 0.01 || math.Abs(gotH-wantH) > 0.01 {
			t.Errorf("纸张 %s 前后端不一致：前端 %gx%g，后端 %gx%g", name, wantW, wantH, gotW, gotH)
		}
	}
	t.Logf("前后端纸张规格一致，共 %d 项", len(ms))
}

// TestPaperSizeAliases 保留旧调用方使用的别名。
func TestPaperSizeAliases(t *testing.T) {
	cases := map[string][2]float64{
		"a4":      {210, 297},
		"A4 ":     {210, 297},
		"80MM":    {80, 200},
		"6R":      {102, 152},
		"241x140": {241, 140},
		"210×297": {210, 297},
	}
	for in, want := range cases {
		w, h := PaperSizeMM(in)
		if math.Abs(w-want[0]) > 0.01 || math.Abs(h-want[1]) > 0.01 {
			t.Errorf("PaperSizeMM(%q) = %gx%g，期望 %gx%g", in, w, h, want[0], want[1])
		}
	}
}
