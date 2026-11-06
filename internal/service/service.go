// Package service 实现核心业务逻辑：打印、上传取件、隔空打印、设备管理、记账。
package service

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"printbox/internal/config"
	"printbox/internal/convert"
	"printbox/internal/pdf"
	"printbox/internal/printer"
	"printbox/internal/store"
)

type Service struct {
	cfg    *config.Config
	store  *store.Store
	engine printer.Engine
	conv   *convert.Converter
}

func New(cfg *config.Config, st *store.Store, eng printer.Engine) *Service {
	return &Service{
		cfg:    cfg,
		store:  st,
		engine: eng,
		conv:   convert.New(cfg.Printer.SofficePath, cfg.Printer.MaxConvert),
	}
}

// auth 校验 secret_key（外网接口鉴权）。token 为空表示局域网模式，不校验。
func (s *Service) auth(secretKey string) bool {
	if s.cfg.Server.Token == "" {
		return true
	}
	return secretKey == s.cfg.Server.Token
}

// AuthRequest 校验管理接口的访问令牌（X-Server-Token header）。
// 接受两种：登录会话 token（admin 登录后签发），或服务端 OP_SERVER_TOKEN（程序接口）。
// 未设置 OP_SERVER_TOKEN 时，必须使用登录会话 token（后台登录）。
func (s *Service) AuthRequest(token string) bool {
	// 登录会话 token 优先
	if s.ValidSession(token) {
		return true
	}
	// 服务端令牌（接口打印用），设置后才生效
	if s.cfg.Server.Token != "" && token == s.cfg.Server.Token {
		return true
	}
	return false
}

// genNumeric 生成 n 位数字码（取件码/分享码）。
func genNumeric(n int) string {
	max := big.NewInt(1)
	for i := 0; i < n; i++ {
		max.Mul(max, big.NewInt(10))
	}
	v, err := rand.Int(rand.Reader, max)
	if err != nil {
		v = big.NewInt(time.Now().UnixNano() % max.Int64())
	}
	return fmt.Sprintf("%0*d", n, v.Int64())
}

// uploadDir 返回上传文件根目录。
func (s *Service) uploadDir() string {
	dir := s.cfg.Upload.Dir
	if dir == "" {
		dir = "/data/uploads"
	}
	return dir
}

// saveUpload 保存上传文件，返回落盘路径。
func (s *Service) saveUpload(filename string, data []byte) (string, error) {
	dir := s.uploadDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%d_%s", time.Now().UnixNano(), filepath.Base(filename))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// SaveImage 保存收款码等图片，返回可经 /static 访问的相对路径。
func (s *Service) SaveImage(filename string, data []byte) (string, error) {
	dir := filepath.Join(s.uploadDir(), "qr")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("qr_%d_%s", time.Now().UnixNano(), filepath.Base(filename))
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		return "", err
	}
	return "/static/qr/" + name, nil
}

// isImage 通过魔数判断文件是否为图片（JPEG/PNG/GIF）。
func isImage(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	if data[0] == 0xFF && data[1] == 0xD8 {
		return true // JPEG
	}
	if data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G' {
		return true // PNG
	}
	if data[0] == 'G' && data[1] == 'I' && data[2] == 'F' {
		return true // GIF
	}
	return false
}

// isPDF 判断是否为 PDF 文件。
func isPDF(data []byte) bool {
	return len(data) >= 4 && data[0] == '%' && data[1] == 'P' && data[2] == 'D' && data[3] == 'F'
}

// toPrintablePDF 将任意上传内容统一转为可打印的 PDF 字节：
//   - PDF：原样返回（converted=false）
//   - 图片：纯 Go 转单页 PDF（converted=true）
//   - Office（doc/docx/xls/xlsx/ppt/pptx/rtf/txt 等）：调用 LibreOffice 转换（converted=true）
//
// converted 表示返回的 data 是"新生成"的（非原始字节），调用方据此决定是否替换落盘内容。
func (s *Service) toPrintablePDF(filename string, data []byte) ([]byte, bool, error) {
	if isPDF(data) {
		return data, false, nil
	}
	if isImage(data) {
		out, err := pdf.ImageToPDF(data)
		if err != nil {
			return nil, false, err
		}
		return out, true, nil
	}
	if convert.IsOffice(filename) {
		if !s.conv.Available() {
			return nil, false, convert.ErrUnavailable
		}
		out, err := s.conv.ToPDF(filename, data)
		if err != nil {
			return nil, false, err
		}
		return out, true, nil
	}
	return nil, false, convert.ErrUnsupported
}

// SupportInfo 顾客端可上传的格式与能力（前端据此生成文件选择框的 accept）。
type SupportInfo struct {
	Office     bool     `json:"office"`     // 是否支持 Office 转换（full 镜像）
	Accept     string   `json:"accept"`     // 文件选择框的 accept 值
	Hint       string   `json:"hint"`       // 顾客可见的提示文案
	TotalPages int      `json:"total_pages,omitempty"`
	Formats    []string `json:"formats"`
}

// SupportInfo 返回当前部署能力。轻量镜像不声称支持 Word/Excel/PPT，
// 避免顾客选了必然失败的文件、再看到「请使用 printbox:full 镜像」这种术语。
func (s *Service) SupportInfo() *SupportInfo {
	office := s.conv.Available()
	accept := ".pdf,image/*"
	formats := []string{"PDF", "图片"}
	if office {
		accept = ".pdf,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.rtf,.txt,image/*"
		formats = append(formats, "Word", "Excel", "PPT", "TXT")
	}
	hint := "支持 PDF 和图片（照片/截图）。对不支持的文件，可在店内电脑上另存为 PDF 后再上传。"
	if office {
		hint = "支持 PDF、图片、Word / Excel / PPT 文档。"
	}
	return &SupportInfo{Office: office, Accept: accept, Hint: hint, Formats: formats}
}

// CustomerFriendlyErr 把技术错误转成顾客能看懂的话。
// 顾客看到「LibreOffice / 镜像」只会觉得系统坏了，应当给可执行的下一步。
func (s *Service) CustomerFriendlyErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, convert.ErrUnavailable) {
		return fmt.Errorf("暂不支持 Word/Excel/PPT 文档，请在电脑上另存为 PDF 后重新上传，或交给店员处理")
	}
	if errors.Is(err, convert.ErrUnsupported) {
		return fmt.Errorf("这个文件格式暂不支持，请上传 PDF 或图片")
	}
	return err
}

// unitPrice 单价（分/页），作为计价项未匹配时的默认回退。
func (s *Service) unitPrice() int {
	unit := 20
	if v, err := s.store.GetSetting("unit_price"); err == nil && v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			unit = n
		}
	}
	return unit
}

// payMode 返回当前支付模式：trust（信任，付款即发码）或 review（审核，确认后发码）。
func (s *Service) payMode() string {
	mode, _ := s.store.GetSetting("pay_mode")
	if mode == "" {
		return "trust"
	}
	return mode
}
