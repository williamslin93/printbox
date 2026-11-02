package service

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// AccountInfo 账户信息（我的账户页）。
type AccountInfo struct {
	AdminPasswordSet bool   `json:"admin_password_set"` // 是否已设置后台密码
	SecretKey        string `json:"secret_key"`          // 外网接口鉴权 secret_key
}

// GetAccountInfo 返回账户信息（secret_key 明文展示，便于复制）。
func (s *Service) GetAccountInfo() *AccountInfo {
	_, pwHash := s.adminPassword()
	return &AccountInfo{
		AdminPasswordSet: pwHash != "",
		SecretKey:        s.cfg.Server.Token,
	}
}

// hashPassword 对密码做 SHA-256 哈希（盐固定简单实现，足够轻量场景）。
func hashPassword(pw string) string {
	h := sha256.Sum256([]byte("printbox:" + pw))
	return hex.EncodeToString(h[:])
}

// adminPassword 返回当前 admin 密码哈希（空串表示未设置）。
func (s *Service) adminPassword() (string, string) {
	h, _ := s.store.GetSetting("admin_password_hash")
	return "admin_password_hash", h
}

// SetAdminPassword 设置或修改后台管理密码（空串清除密码）。
func (s *Service) SetAdminPassword(oldPw, newPw string) error {
	_, curHash := s.adminPassword()
	if curHash != "" && hashPassword(oldPw) != curHash {
		return fmt.Errorf("原密码错误")
	}
	if newPw == "" {
		return s.store.DeleteSetting("admin_password_hash")
	}
	return s.store.SetSetting("admin_password_hash", hashPassword(newPw))
}

// VerifyAdminPassword 校验后台密码（未设置则视为无需密码，返回 true）。
func (s *Service) VerifyAdminPassword(pw string) bool {
	_, curHash := s.adminPassword()
	if curHash == "" {
		return true
	}
	return hashPassword(pw) == curHash
}

// ResetSecretKey 生成新的 secret_key 并返回（用于外网接口鉴权）。
func (s *Service) ResetSecretKey() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
