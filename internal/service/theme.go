package service

import "fmt"

// ThemeColor 系统主题色（持久化到后端，供管理端与顾客端共享）。
const defaultThemeColor = "#2563eb"

// GetThemeColor 返回当前主题色（未设置返回默认值）。
func (s *Service) GetThemeColor() string {
	v, err := s.store.GetSetting("theme_color")
	if err != nil || v == "" {
		return defaultThemeColor
	}
	return v
}

// SetThemeColor 设置主题色（空或默认值则清除回退默认）。
func (s *Service) SetThemeColor(color string) error {
	if color == "" || color == defaultThemeColor {
		return s.store.DeleteSetting("theme_color")
	}
	return s.store.SetSetting("theme_color", color)
}

// ---- 外观偏好（语言 / 字号 / 昼夜模式）后端持久化 ----
//
// 背景：v0.1.20 之前语言、字号、昼夜模式只存 localStorage，换浏览器或清缓存即丢失，
// 多端（店主电脑 / 手机）也无法保持一致。这里统一落库到 settings 表，前端启动时拉取。

// Appearance 外观偏好。
type Appearance struct {
	Lang     string `json:"lang"`      // zh-CN / en
	FontSize string `json:"font_size"` // small / medium / large
	Dark     bool   `json:"dark"`      // 昼夜模式
	Theme    string `json:"theme"`     // 主题色（与 theme_color 同源，便于一次拉全）

	darkSet bool // 请求中是否显式提供了 dark 字段
}

// SetDarkProvided 标记请求中显式提供了 dark 字段（允许写入 false）。
func (a *Appearance) SetDarkProvided(v bool) {
	a.Dark = v
	a.darkSet = true
}

// 合法取值
var (
	validLangs     = map[string]bool{"zh-CN": true, "en": true}
	validFontSizes = map[string]bool{"small": true, "medium": true, "large": true}
)

// GetAppearance 读取外观偏好（未设置时返回默认值）。
func (s *Service) GetAppearance() *Appearance {
	a := &Appearance{Lang: "zh-CN", FontSize: "medium"}
	if v, err := s.store.GetSetting("ui_lang"); err == nil && validLangs[v] {
		a.Lang = v
	}
	if v, err := s.store.GetSetting("ui_font_size"); err == nil && validFontSizes[v] {
		a.FontSize = v
	}
	if v, err := s.store.GetSetting("ui_dark"); err == nil {
		a.Dark = v == "1" || v == "true"
	}
	a.Theme = s.GetThemeColor()
	return a
}

// SaveAppearance 保存外观偏好（空字段表示不修改）。
func (s *Service) SaveAppearance(a *Appearance) (*Appearance, error) {
	if a == nil {
		return nil, fmt.Errorf("参数为空")
	}
	if a.Lang != "" {
		if !validLangs[a.Lang] {
			return nil, fmt.Errorf("不支持的语言：%s", a.Lang)
		}
		if err := s.store.SetSetting("ui_lang", a.Lang); err != nil {
			return nil, err
		}
	}
	if a.FontSize != "" {
		if !validFontSizes[a.FontSize] {
			return nil, fmt.Errorf("不支持的字号：%s", a.FontSize)
		}
		if err := s.store.SetSetting("ui_font_size", a.FontSize); err != nil {
			return nil, err
		}
	}
	// 昼夜模式需要允许显式写 false，因此由前端始终带上该字段；
	// 这里只要请求里带了 dark 字段（即使 false）就落库（见 router 层的指针处理）。
	if v := a.storeDark(); v != nil {
		val := "0"
		if *v {
			val = "1"
		}
		if err := s.store.SetSetting("ui_dark", val); err != nil {
			return nil, err
		}
	}
	if a.Theme != "" {
		if err := s.SetThemeColor(a.Theme); err != nil {
			return nil, err
		}
	}
	return s.GetAppearance(), nil
}

// storeDark 返回需要落库的昼夜模式值（nil 表示未提供）。
func (a *Appearance) storeDark() *bool {
	if !a.darkSet {
		return nil
	}
	v := a.Dark
	return &v
}

// SetAppearanceDark 显式设置昼夜模式（允许 false）。
func (s *Service) SetAppearanceDark(dark bool) error {
	val := "0"
	if dark {
		val = "1"
	}
	return s.store.SetSetting("ui_dark", val)
}
