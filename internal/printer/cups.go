package printer

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

// CUPSEngine 通过宿主 CUPS 的 lp/lpstat 命令打印。
// 需要镜像内安装 cups-client（alpine: apk add cups-client）。
type CUPSEngine struct {
	printerName string
}

func (e *CUPSEngine) Name() string { return "cups" }

func (e *CUPSEngine) Print(job Job) error {
	data, err := payload(job)
	if err != nil {
		return err
	}
	args := []string{}
	if e.printerName != "" {
		args = append(args, "-d", e.printerName)
	}
	if job.Copies > 1 {
		args = append(args, "-n", fmt.Sprintf("%d", job.Copies))
	}
	if job.Grayscale {
		args = append(args, "-o", "print-color-mode=monochrome")
	}
	if job.Duplex {
		args = append(args, "-o", "sides=two-sided-long-edge")
	}
	args = append(args, "-")

	cmd := exec.Command("lp", args...)
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("lp 执行失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (e *CUPSEngine) ListPrinters() ([]string, error) {
	out, err := exec.Command("lpstat", "-p", "-d").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("lpstat 执行失败: %w", err)
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "printer ") {
			names = append(names, strings.Fields(line)[1])
		}
	}
	return names, nil
}
