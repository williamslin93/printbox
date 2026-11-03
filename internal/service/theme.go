package service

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
