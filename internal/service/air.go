package service

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"printbox/internal/pdf"
	"printbox/internal/printer"
	"printbox/internal/store"
)

// AirShare 隔空打印分享（局域网 H5 版）。
type AirShare struct {
	Code      string `json:"code"`
	Printer   string `json:"printer"`
	Password  string `json:"password"`   // 可选口令
	MaxTimes  int    `json:"max_times"`  // 打印次数上限
	UsedTimes int    `json:"used_times"` // 已打印次数
	ExpireAt  int64  `json:"expire_at"`  // 过期时间（Unix 秒）
}

// CreateShare 创建隔空打印分享。
func (s *Service) CreateShare(printerName, password string, maxTimes, expireHours int) (*AirShare, error) {
	if maxTimes <= 0 {
		maxTimes = 50
	}
	if expireHours <= 0 {
		expireHours = 24
	}
	share := &AirShare{
		Code:     genNumeric(8),
		Printer:  printerName,
		Password: password,
		MaxTimes: maxTimes,
		ExpireAt: time.Now().Add(time.Duration(expireHours) * time.Hour).Unix(),
	}
	if err := s.store.SetJSONSetting("share_"+share.Code, share); err != nil {
		return nil, err
	}
	return share, nil
}

// GetShare 查询分享信息（不泄露口令：返回时清空）。
func (s *Service) GetShare(code string) (*AirShare, error) {
	var sh AirShare
	if err := s.store.GetJSONSetting("share_"+code, &sh); err != nil {
		return nil, err
	}
	if sh.Code == "" {
		return nil, fmt.Errorf("分享不存在")
	}
	return &sh, nil
}

// ListShares 列出全部隔空打印分享。
func (s *Service) ListShares() ([]*AirShare, error) {
	m, err := s.store.ListSettingsByPrefix("share_")
	if err != nil {
		return nil, err
	}
	var out []*AirShare
	for _, v := range m {
		sh := &AirShare{}
		if err := json.Unmarshal([]byte(v), sh); err != nil || sh.Code == "" {
			continue
		}
		out = append(out, sh)
	}
	if out == nil {
		out = []*AirShare{}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}

// DeleteShare 删除隔空打印分享。
func (s *Service) DeleteShare(code string) error {
	return s.store.DeleteSetting("share_" + code)
}

// AirUpload 通过分享码上传并直接打印。
func (s *Service) AirUpload(code, password string, data []byte, filename string) error {
	sh, err := s.GetShare(code)
	if err != nil {
		return err
	}
	if sh.Password != "" && sh.Password != password {
		return fmt.Errorf("口令错误")
	}
	if time.Now().Unix() > sh.ExpireAt {
		return fmt.Errorf("分享已过期")
	}
	if sh.UsedTimes >= sh.MaxTimes {
		return fmt.Errorf("已达打印次数上限")
	}

	if isImage(data) {
		if data, err = pdf.ImageToPDF(data); err != nil {
			return err
		}
	}
	printerName := sh.Printer
	if printerName == "" {
		printerName = s.cfg.Printer.Name
	}

	jobID := uuid.NewString()
	pjob := printer.Job{
		ID:          jobID,
		Content:     data,
		PaperSize:   s.cfg.Printer.PaperSize,
		Copies:      1,
		PrinterName: printerName,
	}
	if err := s.engine.Print(pjob); err != nil {
		return err
	}

	sh.UsedTimes++
	_ = s.store.SetJSONSetting("share_"+code, sh)

	now := time.Now().Unix()
	j := &store.Job{
		ID:        jobID,
		Filename:  filename,
		Status:    "printed",
		Printer:   printerName,
		Copies:    1,
		PaperSize: s.cfg.Printer.PaperSize,
		PayStatus: "confirmed",
		PayMethod: "air",
		CreatedAt: now,
		PrintedAt: now,
	}
	return s.store.CreateJob(j)
}
