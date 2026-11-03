package service

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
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

// VerifyAdminPassword 校验后台密码。密码未设置时，默认接受 admin/admin。
func (s *Service) VerifyAdminPassword(pw string) bool {
	_, curHash := s.adminPassword()
	if curHash == "" {
		// 默认账号 admin / admin
		return pw == "admin"
	}
	return hashPassword(pw) == curHash
}

// ---- 登录会话 ----

// sessionStore 保存登录会话（内存态，重启失效）。
var (
	sessionMu     sync.RWMutex
	sessionTokens = map[string]int64{} // token -> 过期时间戳
	sessionTTL    = 24 * time.Hour
)

// Login 校验 admin 账号密码，成功返回一个会话 token。
func (s *Service) Login(username, password string) (string, error) {
	if username != "admin" {
		return "", fmt.Errorf("账号或密码错误")
	}
	if !s.VerifyAdminPassword(password) {
		return "", fmt.Errorf("账号或密码错误")
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	sessionMu.Lock()
	sessionTokens[token] = time.Now().Add(sessionTTL).Unix()
	sessionMu.Unlock()
	return token, nil
}

// ValidSession 判断会话 token 是否有效。
func (s *Service) ValidSession(token string) bool {
	if token == "" {
		return false
	}
	sessionMu.RLock()
	exp, ok := sessionTokens[token]
	sessionMu.RUnlock()
	if !ok {
		return false
	}
	return time.Now().Unix() < exp
}

// ResetSecretKey 生成新的 secret_key 并返回（用于外网接口鉴权）。
func (s *Service) ResetSecretKey() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
