package service

// ListDevices 返回已记录过的终端设备（IP）。
func (s *Service) ListDevices() ([]string, error) {
	var devs []string
	if err := s.store.GetJSONSetting("devices", &devs); err != nil {
		return nil, err
	}
	return devs, nil
}

// ListBanned 返回被禁止的设备（IP）。
func (s *Service) ListBanned() ([]string, error) {
	var banned []string
	if err := s.store.GetJSONSetting("banned_devices", &banned); err != nil {
		return nil, err
	}
	return banned, nil
}

// RecordDevice 记录一个终端设备（去重）。
func (s *Service) RecordDevice(ip string) {
	var devs []string
	_ = s.store.GetJSONSetting("devices", &devs)
	for _, d := range devs {
		if d == ip {
			return
		}
	}
	devs = append(devs, ip)
	_ = s.store.SetJSONSetting("devices", devs)
}

// BanDevice 禁止指定 IP 设备。
func (s *Service) BanDevice(ip string) error {
	var banned []string
	_ = s.store.GetJSONSetting("banned_devices", &banned)
	for _, d := range banned {
		if d == ip {
			return nil
		}
	}
	banned = append(banned, ip)
	return s.store.SetJSONSetting("banned_devices", banned)
}

// ActivateDevice 解除对指定 IP 设备的禁止。
func (s *Service) ActivateDevice(ip string) error {
	var banned []string
	_ = s.store.GetJSONSetting("banned_devices", &banned)
	var out []string
	for _, d := range banned {
		if d != ip {
			out = append(out, d)
		}
	}
	return s.store.SetJSONSetting("banned_devices", out)
}

// IsBanned 判断设备是否被禁止。
func (s *Service) IsBanned(ip string) bool {
	var banned []string
	_ = s.store.GetJSONSetting("banned_devices", &banned)
	for _, d := range banned {
		if d == ip {
			return true
		}
	}
	return false
}
