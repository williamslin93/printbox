package service

import "testing"

// TestCalcAmount 锁定计价口径：单 价 × 页数 × 份数。
// 背景：v0.1.24 的自助通道只乘了份数，10 页文档只收 1 页的钱，
// 这个测试用于防止再次回归。
func TestCalcAmount(t *testing.T) {
	cases := []struct {
		name        string
		unit, pages int
		copies      int
		want        int
	}{
		{"1页1份", 20, 1, 1, 20},
		{"10页1份", 20, 10, 1, 200},
		{"10页3份", 20, 10, 3, 600},
		{"50页3份", 20, 50, 3, 3000},
		{"彩色1.5元10页", 150, 10, 1, 1500},
		{"页数0归一为1", 20, 0, 1, 20},
		{"份数0归一为1", 20, 5, 0, 100},
		{"页数与份数都为0", 20, 0, 0, 20},
		{"页数负数归一为1", 20, -3, 2, 40},
		{"单价0返回0", 0, 10, 1, 0},
		{"单价负数返回0", -5, 10, 1, 0},
	}
	for _, c := range cases {
		if got := CalcAmount(c.unit, c.pages, c.copies); got != c.want {
			t.Errorf("%s: CalcAmount(%d,%d,%d) = %d, 期望 %d",
				c.name, c.unit, c.pages, c.copies, got, c.want)
		}
	}
}

// TestCalcAmountNeverZeroForPositiveInput 有内容、有单价时不该出现 0 元单。
func TestCalcAmountNeverZeroForPositiveInput(t *testing.T) {
	for pages := 1; pages <= 100; pages++ {
		for copies := 1; copies <= 5; copies++ {
			if got := CalcAmount(20, pages, copies); got <= 0 {
				t.Fatalf("pages=%d copies=%d 得到 %d，不应为 0", pages, copies, got)
			}
		}
	}
}

// TestPaySettled 付款结清判定：paid / confirmed 算结清，unpaid 与其他不算。
func TestPaySettled(t *testing.T) {
	settled := []string{"paid", "confirmed"}
	unsettled := []string{"unpaid", "", "refunded", "pending"}
	for _, s := range settled {
		if !paySettled(s) {
			t.Errorf("paySettled(%q) = false, 期望 true", s)
		}
	}
	for _, s := range unsettled {
		if paySettled(s) {
			t.Errorf("paySettled(%q) = true, 期望 false", s)
		}
	}
}
