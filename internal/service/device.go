package service

// Device 接入设备信息。
type Device struct {
	IP     string `json:"ip"`     // 终端 IP
	DevNo  string `json:"dev_no"` // 设备号（终端唯一标识，缺省=IP）
	Remark string `json:"remark"` // 备注
}

// ListDevices 返回已记录过的终端设备。
// 兼容旧数据：历史存的可能是纯字符串数组，统一转成 Device 结构。
func (s *Service) ListDevices() ([]Device, error) {
	var raw []interface{}
	if err := s.store.GetJSONSetting("devices", &raw); err != nil {
		return nil, err
	}
	devs := make([]Device, 0, len(raw))
	for _, it := range raw {
		switch v := it.(type) {
		case string:
			devs = append(devs, Device{IP: v, DevNo: v})
		case map[string]interface{}:
			d := Device{}
			if ip, ok := v["ip"].(string); ok {
				d.IP = ip
			}
			if no, ok := v["dev_no"].(string); ok {
				d.DevNo = no
			}
			if r, ok := v["remark"].(string); ok {
				d.Remark = r
			}
			if d.IP != "" {
				if d.DevNo == "" {
					d.DevNo = d.IP
				}
				devs = append(devs, d)
			}
		}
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
	devs, _ := s.ListDevices()
	for _, d := range devs {
		if d.IP == ip {
			return
		}
	}
	devs = append(devs, Device{IP: ip, DevNo: ip})
	_ = s.store.SetJSONSetting("devices", devs)
}

// UpdateDevice 更新设备备注/设备号（按 IP 匹配）。
func (s *Service) UpdateDevice(ip, devNo, remark string) error {
	devs, _ := s.ListDevices()
	for i, d := range devs {
		if d.IP == ip {
			devs[i].DevNo = devNo
			devs[i].Remark = remark
			return s.store.SetJSONSetting("devices", devs)
		}
	}
	return nil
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
