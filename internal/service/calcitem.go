package service

import (
	"fmt"
	"time"

	"printbox/internal/store"
)

// ---- 计价项（多计价项：按纸张/颜色/单双面分别定价） ----

// ListCalcItems 返回计价项列表。
func (s *Service) ListCalcItems() ([]*store.CalculateItem, error) {
	return s.store.CalcItems()
}

// SaveCalcItem 新增或更新计价项。
func (s *Service) SaveCalcItem(item *store.CalculateItem) error {
	if item == nil {
		return fmt.Errorf("计价项不能为空")
	}
	if item.Name == "" {
		return fmt.Errorf("计价项名称不能为空")
	}
	if item.Price <= 0 {
		return fmt.Errorf("单价必须大于 0")
	}
	if item.ID == "" {
		item.ID = fmt.Sprintf("c%d", time.Now().UnixNano())
	}
	items, err := s.store.CalcItems()
	if err != nil {
		return err
	}
	found := false
	for i, it := range items {
		if it.ID == item.ID {
			items[i] = item
			found = true
			break
		}
	}
	if !found {
		items = append(items, item)
	}
	return s.store.SaveCalcItems(items)
}

// RemoveCalcItem 删除计价项。
func (s *Service) RemoveCalcItem(id string) error {
	items, err := s.store.CalcItems()
	if err != nil {
		return err
	}
	out := items[:0]
	for _, it := range items {
		if it.ID != id {
			out = append(out, it)
		}
	}
	return s.store.SaveCalcItems(out)
}

// SaveCalcItems 整体保存计价项列表（前端排序/批量编辑用）。
func (s *Service) SaveCalcItems(items []*store.CalculateItem) error {
	return s.store.SaveCalcItems(items)
}

// CalcAmount 计费金额（分）＝ 单价 × 文档页数 × 份数。
//
// 这是全系统唯一的计价入口：顾客自助、本机计价、模板打印都必须走它，
// 避免各通道各写一份而漂移（v0.1.24 的自助通道就是因为漏乘页数，10 页只收 1 页的钱）。
// 页数/份数非法时按 1 处理，保证不会出现 0 元单。
func CalcAmount(unit, pages, copies int) int {
	if pages <= 0 {
		pages = 1
	}
	if copies <= 0 {
		copies = 1
	}
	if unit <= 0 {
		return 0
	}
	return unit * pages * copies
}

// priceFor 计价（单位：分）＝ 匹配的计价项单价 × 份数。
// 优先匹配计价项（纸张/颜色/单双面精确匹配，任意=-1），无匹配则回退到系统 unit_price。
//
// Deprecated: 不参与页数，仅用于没有文档页数概念的旧调用点。
// 新代码请用 priceForPages。
func (s *Service) priceFor(copies int, paper string, color, duplex bool) int {
	if copies <= 0 {
		copies = 1
	}
	unit := s.matchUnitPrice(paper, color, duplex)
	return CalcAmount(unit, 1, copies)
}

// priceForPages 按「单价 × 页数 × 份数」计价（单位：分）。
func (s *Service) priceForPages(pages, copies int, paper string, color, duplex bool) int {
	unit := s.matchUnitPrice(paper, color, duplex)
	return CalcAmount(unit, pages, copies)
}

// matchUnitPrice 匹配计价项单价；无匹配返回默认 unitPrice。
func (s *Service) matchUnitPrice(paper string, color, duplex bool) int {
	items, err := s.store.CalcItems()
	if err == nil && len(items) > 0 {
		c := 0
		if color {
			c = 1
		}
		d := 0
		if duplex {
			d = 1
		}
		// 精确匹配优先，其次任意匹配
		var fallback *store.CalculateItem
		for _, it := range items {
			if !it.Enabled {
				continue
			}
			if it.Paper != "" && it.Paper != paper {
				continue
			}
			if it.Color != -1 && it.Color != c {
				continue
			}
			if it.Duplex != -1 && it.Duplex != d {
				continue
			}
			if it.Paper == paper && it.Color == c && it.Duplex == d {
				return it.Price
			}
			if fallback == nil {
				fallback = it
			}
		}
		if fallback != nil {
			return fallback.Price
		}
	}
	return s.unitPrice()
}
