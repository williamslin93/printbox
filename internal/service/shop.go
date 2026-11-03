package service

import (
	"fmt"
	"strings"
	"time"

	"printbox/internal/store"
)

// ---- 店铺信息 + 一机一码（自助打印商户侧，本地单机版） ----

// GetShopInfo 返回店铺信息（无则返回空结构）。
func (s *Service) GetShopInfo() (*store.ShopInfo, error) {
	return s.store.ShopInfo()
}

// SaveShopInfo 保存店铺信息。店铺码首次为空时自动生成 6 位码。
func (s *Service) SaveShopInfo(info *store.ShopInfo) error {
	if info == nil {
		return fmt.Errorf("店铺信息不能为空")
	}
	if info.Name == "" {
		return fmt.Errorf("店铺名称不能为空")
	}
	if info.Code == "" {
		info.Code = genNumeric(6)
	}
	if info.CreatedAt == 0 {
		info.CreatedAt = time.Now().Unix()
	}
	return s.store.SaveShopInfo(info)
}

// ToggleShopStatus 切换营业状态（1=营业 0=打烊）。
func (s *Service) ToggleShopStatus(open bool) error {
	info, err := s.store.ShopInfo()
	if err != nil {
		return err
	}
	info.Open = open
	return s.store.SaveShopInfo(info)
}

// ShopToday 店铺今日数据（复刻原版 self/store/today）。
type ShopToday struct {
	Order        int `json:"order"`         // 今日订单数
	Amount       int `json:"amount"`        // 今日订单金额（分）
	ProfitAmount int `json:"profit_amount"` // 今日收益金额（分）
	Refund       int `json:"refund"`        // 今日退款金额（分）
	Print        int `json:"print"`         // 今日打印任务数
	Copies       int `json:"copies"`        // 今日打印份数
	Pages        int `json:"pages"`         // 今日纸张页数
}

// ShopTrendPoint 店铺趋势单日数据。
type ShopTrendPoint struct {
	Date  string `json:"date"`
	Doc   int    `json:"doc"`   // 文档打印量
	Photo int    `json:"photo"` // 照片打印量
	All   int    `json:"all"`   // 全部打印量
}

// ShopOverview 店铺概况（复刻原版 self/store/get 返回的 data）。
type ShopOverview struct {
	*store.ShopInfo
	OrderTotal   int `json:"order_total"`   // 订单总数
	RefundTotal  int `json:"refund_total"`  // 退款订单数
	OrderAmount  int `json:"order_amount"`  // 订单金额（分）
	RefundAmount int `json:"refund_amount"` // 退款金额（分）
	ProfitAmount int `json:"profit_amount"` // 收益金额（分）
	CashAmount   int `json:"cash_amount"`   // 已提现金额（分）
}

// ShopToday 返回今日数据。
func (s *Service) ShopToday() (*ShopToday, error) {
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	st := &ShopToday{}
	// 今日订单数 = 今日非退款订单
	_ = s.store.QueryRow(`SELECT COUNT(*) FROM jobs WHERE created_at>=? AND refund=0`, todayStart).Scan(&st.Order)
	// 今日订单金额 = 非退款订单金额合计
	_ = s.store.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM jobs WHERE created_at>=? AND refund=0`, todayStart).Scan(&st.Amount)
	// 今日退款金额
	_ = s.store.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM jobs WHERE created_at>=? AND refund=1`, todayStart).Scan(&st.Refund)
	// 收益 = 订单金额 - 退款
	st.ProfitAmount = st.Amount - st.Refund
	// 打印任务数（已打印）
	_ = s.store.QueryRow(`SELECT COUNT(*) FROM jobs WHERE created_at>=? AND status='printed'`, todayStart).Scan(&st.Print)
	// 打印份数
	_ = s.store.QueryRow(`SELECT COALESCE(SUM(copies),0) FROM jobs WHERE created_at>=? AND status='printed'`, todayStart).Scan(&st.Copies)
	// 纸张页数（份数近似作为页数）
	st.Pages = st.Copies
	return st, nil
}

// ShopTrend 返回近 N 天趋势（按文档/照片分组，复刻原版 self/store/trend）。
func (s *Service) ShopTrend(days int) ([]*ShopTrendPoint, error) {
	if days <= 0 {
		days = 7
	}
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	start := todayStart - int64((days-1)*86400)

	// 文档/照片按 pay_method 近似划分：照片打印走 air/self 且 paper_size 含"寸"或照片，文档为其余
	type key struct {
		date  string
		photo bool
	}
	sum := map[key]int{}
	rows, err := s.store.Query(`SELECT date(created_at,'unixepoch','localtime'), paper_size, SUM(copies) FROM jobs WHERE created_at>=? AND status='printed' GROUP BY date(created_at,'unixepoch','localtime'), paper_size`, start)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var d, ps string
			var c int
			if rows.Scan(&d, &ps, &c) != nil {
				continue
			}
			photo := isPhotoPaper(ps)
			sum[key{d, photo}] += c
		}
	}

	// 填充连续 N 天
	out := make([]*ShopTrendPoint, 0, days)
	for i := days - 1; i >= 0; i-- {
		d := time.Unix(todayStart-int64(i*86400), 0).Format("2006-01-02")
		doc := sum[key{d, false}]
		photo := sum[key{d, true}]
		out = append(out, &ShopTrendPoint{Date: d, Doc: doc, Photo: photo, All: doc + photo})
	}
	return out, nil
}

// isPhotoPaper 判断纸张是否为照片类（含"寸"/"照片"/"photo"）。
func isPhotoPaper(paper string) bool {
	if paper == "" {
		return false
	}
	for _, kw := range []string{"寸", "照片", "photo", "Photo", "证件"} {
		if strings.Contains(paper, kw) {
			return true
		}
	}
	return false
}

// ShopOverview 返回店铺概况（订单/账款汇总，复刻原版 self/store/get）。
func (s *Service) ShopOverview() (*ShopOverview, error) {
	info, err := s.store.ShopInfo()
	if err != nil {
		return nil, err
	}
	ov := &ShopOverview{ShopInfo: info}
	_ = s.store.QueryRow(`SELECT COUNT(*) FROM jobs WHERE refund=0`).Scan(&ov.OrderTotal)
	_ = s.store.QueryRow(`SELECT COUNT(*) FROM jobs WHERE refund=1`).Scan(&ov.RefundTotal)
	_ = s.store.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM jobs WHERE refund=0`).Scan(&ov.OrderAmount)
	_ = s.store.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM jobs WHERE refund=1`).Scan(&ov.RefundAmount)
	ov.ProfitAmount = ov.OrderAmount - ov.RefundAmount
	// 已提现（本单机版暂以退款外的收益近似，预留字段）
	ov.CashAmount = 0
	return ov, nil
}

// ListMachines 返回一机一码设备列表。
func (s *Service) ListMachines() ([]*store.Machine, error) {
	return s.store.Machines()
}

// SaveMachine 新增或更新一台设备（一机一码）。设备码为空时自动生成。
func (s *Service) SaveMachine(m *store.Machine) error {
	if m == nil {
		return fmt.Errorf("设备信息不能为空")
	}
	if m.Name == "" && m.IP == "" {
		return fmt.Errorf("设备名称或 IP 不能为空")
	}
	if m.ID == "" {
		m.ID = fmt.Sprintf("m%d", time.Now().UnixNano())
	}
	if m.Code == "" {
		m.Code = genNumeric(6)
	}
	list, err := s.store.Machines()
	if err != nil {
		return err
	}
	// upsert：按 ID 覆盖
	found := false
	for i, it := range list {
		if it.ID == m.ID {
			list[i] = m
			found = true
			break
		}
	}
	if !found {
		list = append(list, m)
	}
	return s.store.SaveMachines(list)
}

// RemoveMachine 删除一台设备。
func (s *Service) RemoveMachine(id string) error {
	list, err := s.store.Machines()
	if err != nil {
		return err
	}
	out := list[:0]
	for _, it := range list {
		if it.ID != id {
			out = append(out, it)
		}
	}
	return s.store.SaveMachines(out)
}

// ToggleMachine 启用/禁用设备。
func (s *Service) ToggleMachine(id string, enabled bool) error {
	list, err := s.store.Machines()
	if err != nil {
		return err
	}
	for _, it := range list {
		if it.ID == id {
			it.Enabled = enabled
			break
		}
	}
	return s.store.SaveMachines(list)
}

// PaperSpec 内置纸张规格（宽高单位 mm），供店铺设置纸张表格使用。
type PaperSpec struct {
	Name   string  `json:"name"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// paperSpecs 内置纸张规格表。
var paperSpecs = []PaperSpec{
	{Name: "A3", Width: 297, Height: 420},
	{Name: "A4", Width: 210, Height: 297},
	{Name: "A5", Width: 148, Height: 210},
	{Name: "B5", Width: 176, Height: 250},
	{Name: "Letter", Width: 216, Height: 279},
	{Name: "Legal", Width: 216, Height: 356},
	{Name: "5寸", Width: 89, Height: 127},
	{Name: "6寸", Width: 102, Height: 152},
	{Name: "7寸", Width: 127, Height: 178},
	{Name: "8寸", Width: 152, Height: 203},
	{Name: "10寸", Width: 203, Height: 254},
	{Name: "80mm", Width: 80, Height: 0},
	{Name: "58mm", Width: 58, Height: 0},
}

// ListPaperSpecs 返回内置纸张规格表。
func (s *Service) ListPaperSpecs() []PaperSpec {
	return paperSpecs
}
