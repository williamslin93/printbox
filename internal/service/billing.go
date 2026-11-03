package service

import (
	"fmt"

	"printbox/internal/store"
)

// BillingSettings 记账相关系统设置（收款码、计价、支付模式）。
type BillingSettings struct {
	PayMode   string `json:"pay_mode"`   // trust（信任，付款即发码）/ review（审核，确认后发码）
	UnitPrice int    `json:"unit_price"` // 单价，单位：分/页
	WechatQR  string `json:"wechat_qr"`  // 微信收款码图片路径/URL
	AlipayQR  string `json:"alipay_qr"`  // 支付宝收款码图片路径/URL
	Notice    string `json:"notice"`     // 付款说明文案
}

// GetBillingSettings 读取记账设置（缺省给默认值）。
func (s *Service) GetBillingSettings() (*BillingSettings, error) {
	bs := &BillingSettings{PayMode: "trust", UnitPrice: 20}
	if err := s.store.GetJSONSetting("billing", bs); err != nil {
		return nil, err
	}
	if bs.PayMode == "" {
		bs.PayMode = "trust"
	}
	if bs.UnitPrice <= 0 {
		bs.UnitPrice = 20
	}
	return bs, nil
}

// SaveBillingSettings 保存记账设置。
func (s *Service) SaveBillingSettings(bs *BillingSettings) error {
	return s.store.SetJSONSetting("billing", bs)
}

// PublicBilling 返回顾客页所需的公开记账信息（仅收款码与提示语，不含单价/支付模式等敏感设置）。
type PublicBillingInfo struct {
	WechatQR  string `json:"wechat_qr"`
	AlipayQR  string `json:"alipay_qr"`
	Notice    string `json:"notice"`
	ShopName  string `json:"shop_name,omitempty"`  // 店铺名（顾客端标题展示）
	ShopLogo  string `json:"shop_logo,omitempty"`  // 店铺 logo
	Pickup    bool   `json:"pickup"`               // 是否启用取件码（false=上传后直接打印）
	UnitPrice int    `json:"unit_price,omitempty"` // 单价（分/份）
	PayMode   string `json:"pay_mode,omitempty"`   // 支付模式
}

func (s *Service) PublicBilling() (*PublicBillingInfo, error) {
	full, err := s.GetBillingSettings()
	if err != nil {
		return nil, err
	}
	info := &PublicBillingInfo{
		WechatQR: full.WechatQR,
		AlipayQR: full.AlipayQR,
		Notice:   full.Notice,
	}
	if shop, err := s.GetShopInfo(); err == nil && shop != nil {
		info.ShopName = shop.Name
		info.ShopLogo = shop.Logo
		info.Pickup = shop.PickupStatus == 1
	}
	return info, nil
}

// Summary 返回记账统计。
func (s *Service) Summary() (*store.Summary, error) {
	return s.store.Summary()
}

// ListOrders 列出订单，可按支付状态过滤。
func (s *Service) ListOrders(payStatus string) ([]*store.Job, error) {
	return s.store.ListJobs(payStatus, "", 500)
}

// MarkPaid 标记订单已支付（待对账）。
func (s *Service) MarkPaid(id, method string) error {
	return s.store.SetPayStatus(id, "paid", method)
}

// ConfirmPaymentByCode 用户凭取件码确认付款（半自动对账）。
// paidAmount 为用户输入的实付金额（分）。金额匹配则标记已支付。
// 返回是否金额匹配。
func (s *Service) ConfirmPaymentByCode(code, method string, paidAmount int) (bool, error) {
	job, err := s.store.GetJobByCode(code)
	if err != nil {
		return false, err
	}
	if job == nil {
		return false, fmt.Errorf("取件码无效")
	}
	if job.PayStatus == "confirmed" {
		return false, fmt.Errorf("该订单已确认")
	}
	match := paidAmount == job.Amount
	if err := s.store.SetPaidAmount(job.ID, method, paidAmount); err != nil {
		return false, err
	}
	return match, nil
}

// ConfirmPayment 确认到账（对账完成）。
func (s *Service) ConfirmPayment(id, method string) error {
	return s.store.SetPayStatus(id, "confirmed", method)
}

// ---- 订单明细操作（退款 / 备注） ----

// SetRefund 标记订单退款状态。
func (s *Service) SetRefund(id string, refund bool) error {
	if refund {
		// 退款时同步标记支付状态为已退款
		if err := s.store.SetPayStatus(id, "refunded", ""); err != nil {
			return err
		}
	}
	return s.store.SetRefund(id, refund)
}

// SetRemark 设置订单备注。
func (s *Service) SetRemark(id, remark string) error {
	return s.store.SetRemark(id, remark)
}

// GetOrder 返回单个订单详情。
func (s *Service) GetOrder(id string) (*store.Job, error) {
	return s.store.GetJob(id)
}
