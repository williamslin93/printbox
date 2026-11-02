package service

import (
	"sort"
	"time"
)

// StatsPoint 单日打印量（按打印方式分组）。
type StatsPoint struct {
	Date      string `json:"date"`
	Self      int    `json:"self"`      // 自助扫码
	Interface int    `json:"interface"` // 接口/本机打印
	Air       int    `json:"air"`       // 隔空打印
	Internal  int    `json:"internal"`  // 内部通道
}

// NameCount 名称-数量（打印机使用 / 打印方式统计）。
type NameCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Stats 首页统计。
type Stats struct {
	PrinterCount int           `json:"printer_count"` // 已保存打印机数
	TodayCopies  int           `json:"today_copies"`  // 今日打印份数
	TotalCopies  int           `json:"total_copies"`  // 累计打印份数
	Trend        []*StatsPoint `json:"trend"`         // 近15天趋势
	PrinterUsage []*NameCount  `json:"printer_usage"` // 打印机使用排行
	Methods      []*NameCount  `json:"methods"`       // 打印方式分布
}

// methodKey 将支付方式归并为统计口径。
func methodKey(m string) string {
	switch m {
	case "wechat", "alipay", "cash":
		return "self"
	case "interface":
		return "interface"
	case "air":
		return "air"
	case "internal":
		return "internal"
	default:
		return "self"
	}
}

var methodNames = map[string]string{
	"self":      "自助打印",
	"interface": "接口/本机打印",
	"air":       "隔空打印",
	"internal":  "内部通道",
}

// Stats 返回首页统计（15天趋势 + 打印机使用 + 打印方式）。
func (s *Service) Stats() (*Stats, error) {
	st := &Stats{}

	// 已保存打印机数
	st.PrinterCount = 0
	if ps, err := s.store.ListPrinters(); err == nil {
		st.PrinterCount = len(ps)
	}

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()

	// 今日/累计份数（仅统计已打印）
	_ = s.store.QueryRow(`SELECT COALESCE(SUM(copies),0) FROM jobs WHERE created_at>=? AND status='printed'`, todayStart).Scan(&st.TodayCopies)
	_ = s.store.QueryRow(`SELECT COALESCE(SUM(copies),0) FROM jobs WHERE status='printed'`).Scan(&st.TotalCopies)

	// 近15天趋势（按天 + 方式，仅已打印）
	start := todayStart - int64(14*86400)
	trendMap := map[string]*StatsPoint{}
	rows, err := s.store.Query(`SELECT date(created_at,'unixepoch','localtime'), pay_method, SUM(copies) FROM jobs WHERE created_at>=? AND status='printed' GROUP BY date(created_at,'unixepoch','localtime'), pay_method`, start)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var d, m string
			var c int
			if rows.Scan(&d, &m, &c) != nil {
				continue
			}
			p := trendMap[d]
			if p == nil {
				p = &StatsPoint{Date: d}
				trendMap[d] = p
			}
			switch methodKey(m) {
			case "self":
				p.Self += c
			case "interface":
				p.Interface += c
			case "air":
				p.Air += c
			case "internal":
				p.Internal += c
			}
		}
	}
	// 填充连续 15 天
	for i := 14; i >= 0; i-- {
		d := time.Unix(now.Unix()-int64(i*86400), 0).Format("2006-01-02")
		if p, ok := trendMap[d]; ok {
			p.Date = d[5:] // 显示 MM-DD
			st.Trend = append(st.Trend, p)
		} else {
			st.Trend = append(st.Trend, &StatsPoint{Date: d[5:]})
		}
	}

	// 打印机使用排行
	st.PrinterUsage = []*NameCount{}
	if rows2, err := s.store.Query(`SELECT printer, SUM(copies) FROM jobs WHERE printer<>'' AND status='printed' GROUP BY printer ORDER BY SUM(copies) DESC LIMIT 10`); err == nil {
		defer rows2.Close()
		for rows2.Next() {
			var n string
			var c int
			if rows2.Scan(&n, &c) == nil {
				st.PrinterUsage = append(st.PrinterUsage, &NameCount{Name: n, Count: c})
			}
		}
	}

	// 打印方式分布
	methodSum := map[string]int{}
	if rows3, err := s.store.Query(`SELECT pay_method, SUM(copies) FROM jobs WHERE status='printed' GROUP BY pay_method`); err == nil {
		defer rows3.Close()
		for rows3.Next() {
			var m string
			var c int
			if rows3.Scan(&m, &c) == nil {
				methodSum[methodKey(m)] += c
			}
		}
	}
	st.Methods = []*NameCount{}
	keys := make([]string, 0, len(methodSum))
	for k := range methodSum {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return methodSum[keys[i]] > methodSum[keys[j]] })
	for _, k := range keys {
		st.Methods = append(st.Methods, &NameCount{Name: methodNames[k], Count: methodSum[k]})
	}

	return st, nil
}
