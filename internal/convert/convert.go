// Package convert 提供 Office 文档（Word/Excel/PPT 等）→ PDF 的转换能力。
// 依赖 LibreOffice 的 soffice 命令；未安装时返回 ErrUnavailable，调用方自行降级。
package convert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrUnavailable 表示当前环境未安装 LibreOffice（轻量镜像）。
// 文案面向运维/日志；顾客侧请用 service 层的 CustomerErr，不要让终端顾客看到「镜像」这类术语。
var ErrUnavailable = errors.New("未安装 LibreOffice，无法转换 Office 文档（请使用 printbox:full 镜像）")

// ErrUnsupported 表示文件类型不受支持。
var ErrUnsupported = errors.New("不支持的文件格式")

// officeExts 可转换的 Office 扩展名（小写，含点）。
var officeExts = map[string]bool{
	".doc": true, ".docx": true,
	".xls": true, ".xlsx": true, ".csv": true,
	".ppt": true, ".pptx": true,
	".odt": true, ".ods": true, ".odp": true,
	".rtf": true, ".txt": true,
}

// IsOffice 判断文件名是否属于可转换的 Office/文档类型。
func IsOffice(filename string) bool {
	return officeExts[strings.ToLower(filepath.Ext(filename))]
}

// Converter 封装 LibreOffice 转换，带并发限制。
type Converter struct {
	mu      sync.Mutex
	soffice string
	maxProc int
}

// New 创建转换器。sofficePath 为空时自动探测，探测不到也不报错（调用时返回 ErrUnavailable）。
func New(sofficePath string, maxProc int) *Converter {
	if sofficePath == "" {
		sofficePath = detectSoffice()
	}
	if maxProc <= 0 {
		maxProc = 2 // 默认最多 2 个并发转换，保护 3.6G 内存设备
	}
	return &Converter{soffice: sofficePath, maxProc: maxProc}
}

// Available 是否可用（找到了 soffice 命令）。
func (c *Converter) Available() bool { return c.soffice != "" }

// ToPDF 将 Office 文档字节转换为 PDF。返回 PDF 字节。
// filename 仅用于推断扩展名。
func (c *Converter) ToPDF(filename string, data []byte) ([]byte, error) {
	if c.soffice == "" {
		return nil, ErrUnavailable
	}
	if !IsOffice(filename) {
		return nil, ErrUnsupported
	}

	c.mu.Lock() // 串行化，避免并发转换打爆内存
	defer c.mu.Unlock()

	dir, err := os.MkdirTemp("", "pb-conv-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	in := filepath.Join(dir, "input"+filepath.Ext(filename))
	if err := os.WriteFile(in, data, 0o644); err != nil {
		return nil, err
	}

	// --headless --convert-to pdf --outdir <dir> <file>
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, c.soffice,
		"--headless",
		"--norestore",
		"--convert-to", "pdf",
		"--outdir", dir,
		in,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("转换失败: %v: %s", err, strings.TrimSpace(stderr.String()))
	}

	out := filepath.Join(dir, "input.pdf")
	pdfData, err := os.ReadFile(out)
	if err != nil {
		return nil, fmt.Errorf("转换产物缺失: %w", err)
	}
	if len(pdfData) == 0 {
		return nil, fmt.Errorf("转换产物为空")
	}
	return pdfData, nil
}

func detectSoffice() string {
	for _, p := range []string{"soffice", "libreoffice"} {
		if _, err := exec.LookPath(p); err == nil {
			return p
		}
	}
	return ""
}
