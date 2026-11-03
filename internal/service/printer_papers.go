package service

import (
	"printbox/internal/printer"
)

// PrinterPapers 按打印机名称查询其支持的纸张（IPP Get-Printer-Attributes）。
// 未找到打印机或查询失败时回退到内置纸张表，并在 source 中标注来源。
func (s *Service) PrinterPapers(name string) ([]PaperSpec, string) {
	if name != "" {
		printers, err := s.ListManagedPrinters()
		if err == nil {
			for _, p := range printers {
				if p.Name != name {
					continue
				}
				port := p.Port
				if port == 0 {
					port = 631
				}
				path := p.Queue
				if path == "" {
					path = "/ipp/print"
				}
				eng := printer.NewIPPEngine(p.Host, port, path, p.Scheme == "ipps")
				papers, err := eng.GetPapers()
				if err != nil || len(papers) == 0 {
					break // 回退内置表
				}
				out := make([]PaperSpec, 0, len(papers))
				for _, pa := range papers {
					out = append(out, PaperSpec{Name: pa.Name, Width: pa.Width, Height: pa.Height})
				}
				return out, "printer"
			}
		}
	}
	return s.ListPaperSpecs(), "builtin"
}
