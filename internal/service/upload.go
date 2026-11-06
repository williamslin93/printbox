package service

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"printbox/internal/pdf"
	"printbox/internal/store"
)

// Upload 上传文件并生成 6 位取件码，返回订单（含取件码与金额）。
// paperSize/copies 由顾客选择，金额 = 单价 × 页数 × 份数（页数由系统统计）。
// 上传时会尝试将 Office/图片统一转为 PDF 存盘（打印时免二次转换）；
// 若为 Office 且当前镜像未装 LibreOffice，则返回明确错误。
func (s *Service) Upload(filename string, data []byte, paperSize string, copies int) (*store.Job, error) {
	return s.UploadWithIP(filename, data, paperSize, copies, "")
}

// UploadWithIP 上传文件并记录客户端 IP。
func (s *Service) UploadWithIP(filename string, data []byte, paperSize string, copies int, clientIP string) (*store.Job, error) {
	return s.UploadWithIPUrgent(filename, data, paperSize, copies, clientIP, false)
}

// UploadWithIPUrgent 上传文件，记录客户端 IP，并支持加急标记。
// 顾客下单前先校验营业状态：打烊后不再接单，避免顾客付了钱却没人打。
func (s *Service) UploadWithIPUrgent(filename string, data []byte, paperSize string, copies int, clientIP string, urgent bool) (*store.Job, error) {
	if err := s.checkShopOpen(); err != nil {
		return nil, err
	}
	// 统一转为可打印 PDF（图片/Office 自动转换），转换结果落盘
	pdfData, converted, err := s.toPrintablePDF(filename, data)
	if err != nil {
		// 顾客侧不要把「LibreOffice / 镜像」这类术语甩给终端用户
		return nil, s.CustomerFriendlyErr(err)
	}

	// 未发生转换（原本就是 PDF）则原样落盘，否则落盘转换后的 PDF
	if !converted {
		pdfData = data
	}
	path, err := s.saveUpload(rewritePDFName(filename), pdfData)
	if err != nil {
		return nil, err
	}
	if copies <= 0 {
		copies = 1
	}
	if paperSize == "" {
		paperSize = s.cfg.Printer.PaperSize
	}
	// 计费基数：按转换后的 PDF 统计页数（图片算 1 页）
	return s.createJob(filename, path, paperSize, copies, pdf.CountPages(pdfData), clientIP, urgent)
}

// checkShopOpen 校验店铺营业状态。
// 判定"是否开店"用 CreatedAt（SaveShopInfo 首次保存时写入），
// 而不是"名称是否已填"：名称可能后补，Open 初始值又是 false，
// 用名称判定会把"还没配店名的店"误判成"已打烊"。
func (s *Service) checkShopOpen() error {
	shop, err := s.store.ShopInfo()
	if err != nil || shop == nil || shop.CreatedAt == 0 {
		return nil // 从未配置过店铺 = 单机/本机模式，不拦截
	}
	if !shop.Open {
		return fmt.Errorf("本店已打烊，暂停接单，请联系店员")
	}
	return nil
}

// createJob 生成取件码并写入订单。金额 = 单价 × 页数 × 份数。
func (s *Service) createJob(filename, path, paperSize string, copies, pages int, clientIP string, urgent bool) (*store.Job, error) {
	// 生成唯一取件码
	code := genNumeric(6)
	for {
		existing, _ := s.store.GetJobByCode(code)
		if existing == nil {
			break
		}
		code = genNumeric(6)
	}
	if pages <= 0 {
		pages = 1
	}

	job := &store.Job{
		ID:        uuid.NewString(),
		Code:      code,
		Filename:  filename,
		FilePath:  path,
		Status:    "pending",
		Printer:   s.displayPrinterName(s.cfg.Printer.Name),
		Copies:    copies,
		PaperSize: paperSize,
		Pages:     pages,
		Amount:    s.priceForPages(pages, copies, paperSize, false, false),
		PayStatus: "unpaid",
		ClientIP:  clientIP,
		Urgent:    urgent,
		CreatedAt: time.Now().Unix(),
	}
	if err := s.store.CreateJob(job); err != nil {
		return nil, err
	}
	return job, nil
}

// rewritePDFName 将文件名扩展名改为 .pdf（用于转换后落盘）。
func rewritePDFName(filename string) string {
	ext := filepath.Ext(filename)
	if ext == "" {
		return filename + ".pdf"
	}
	return filename[:len(filename)-len(ext)] + ".pdf"
}

// GetByCode 按取件码查询订单（不含有效期校验，供内部/后台使用）。
func (s *Service) GetByCode(code string) (*store.Job, error) {
	return s.store.GetJobByCode(code)
}

// CodeTTL 取件码有效期（秒）。配置 <=0 时回退 24 小时。
func (s *Service) CodeTTL() int64 {
	ttl := s.cfg.Upload.CodeTTL
	if ttl <= 0 {
		ttl = 1440
	}
	return int64(ttl) * 60
}

// CodeExpiredAt 取件码到期时间（Unix 秒）。CreatedAt 为 0 的老数据视为不过期。
func (s *Service) CodeExpiredAt(job *store.Job) int64 {
	if job == nil || job.CreatedAt <= 0 {
		return 0
	}
	return job.CreatedAt + s.CodeTTL()
}

// GetValidByCode 按取件码查询**未过期**的订单；过期返回 nil。
// 顾客侧一律走这里，避免历史取件码被重复使用（旧实现 CodeTTL 配置项从未生效）。
func (s *Service) GetValidByCode(code string) (*store.Job, error) {
	job, err := s.store.GetJobByCode(code)
	if err != nil || job == nil {
		return nil, err
	}
	if exp := s.CodeExpiredAt(job); exp > 0 && time.Now().Unix() > exp {
		return nil, nil
	}
	return job, nil
}

// PrintByCode 凭取件码打印（取件）。
// 付款校验：仅 pay_status ∈ {paid, confirmed} 允许打印（旧实现完全不看付款状态，
// 未付款订单也能出纸，等于取件码是免费打印券）。
// 店主在后台「强制放行」时走 PrintByCodeForce。
// 开启队列审核时，任务需管理员在后台「允许打印」；被拒绝的任务明确提示。
func (s *Service) PrintByCode(code string) error {
	return s.printByCode(code, false)
}

// PrintByCodeForce 店主强制放行打印：跳过付款校验，适用于老顾客赊账、收款码故障等场景。
func (s *Service) PrintByCodeForce(code string) error {
	return s.printByCode(code, true)
}

func (s *Service) printByCode(code string, force bool) error {
	job, err := s.store.GetJobByCode(code)
	if err != nil {
		return err
	}
	if job == nil {
		return fmt.Errorf("取件码无效")
	}
	if exp := s.CodeExpiredAt(job); exp > 0 && time.Now().Unix() > exp {
		return fmt.Errorf("取件码已过期，请联系店员")
	}
	if job.Status == "printed" {
		return fmt.Errorf("该取件码已打印")
	}
	if job.Status == "rejected" {
		return fmt.Errorf("该文件未通过审核，无法打印")
	}
	// 付款校验：未付款不允许出纸
	if !force && !paySettled(job.PayStatus) {
		return fmt.Errorf("该订单尚未完成付款，请先扫码付款后再取件")
	}
	if s.queueReviewEnabled() && job.Status == "pending" {
		return fmt.Errorf("文件正在等待店员确认，请稍候取件")
	}
	if force && !paySettled(job.PayStatus) {
		// 强制放行留痕：备注里记一次，便于事后对账
		note := job.Remark
		if note != "" {
			note += "；"
		}
		note += "店员强制放行（未付款）"
		_ = s.store.SetRemark(job.ID, note)
	}

	if err := s.printJobFile(job); err != nil {
		_ = s.store.UpdateJobStatus(job.ID, "failed")
		return err
	}
	return s.store.MarkPrinted(job.ID)
}

// paySettled 付款是否已结清（已付待核对也算，因为钱已经到账）。
func paySettled(payStatus string) bool {
	return payStatus == "paid" || payStatus == "confirmed"
}

// ConvertToPDF 图片转 PDF（对应 /upload/convert）。
func (s *Service) ConvertToPDF(data []byte) ([]byte, error) {
	return pdf.ImageToPDF(data)
}
