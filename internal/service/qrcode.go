package service

import (
	"github.com/skip2/go-qrcode"
)

// GenerateQRCode 生成指定内容的二维码 PNG（尺寸 256）。
func (s *Service) GenerateQRCode(content string) ([]byte, error) {
	return qrcode.Encode(content, qrcode.Medium, 256)
}
