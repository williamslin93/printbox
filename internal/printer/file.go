package printer

import (
	"fmt"
	"os"
	"path/filepath"
)

// FileEngine 将打印内容落盘到目录，用于开发调试与沙箱验证。
type FileEngine struct {
	dir string
}

func (e *FileEngine) Name() string { return "file" }

func (e *FileEngine) Print(job Job) error {
	data, err := payload(job)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(e.dir, 0o755); err != nil {
		return err
	}
	name := job.ID
	if name == "" {
		name = "job"
	}
	out := filepath.Join(e.dir, name+".pdf")
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("[file-engine] 已输出 %s (%d bytes)\n", out, len(data))
	return nil
}

func (e *FileEngine) ListPrinters() ([]string, error) {
	return []string{"file://" + e.dir}, nil
}
