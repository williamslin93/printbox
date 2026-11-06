// Package router 注册 HTTP 路由。
// 提供打印 / 取件 / 隔空打印 / 记账 / 设备 / 设置等接口。
package router

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"printbox/internal/config"
	"printbox/internal/pdf"
	"printbox/internal/service"
	"printbox/internal/store"
	"printbox/internal/web"
)

func New(cfg *config.Config, svc *service.Service) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())

	// 设备记录 + 黑名单拦截
	r.Use(func(c *gin.Context) {
		ip := c.ClientIP()
		svc.RecordDevice(ip)
		if svc.IsBanned(ip) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "设备已被禁止"})
			return
		}
		c.Next()
	})

	// 管理接口鉴权：设置 OP_SERVER_TOKEN 后，保护管理 API（页面本身公开，数据接口鉴权）。
	// 顾客扫码打印 / 隔空打印 / 打印协议路径保持公开（协议自带 secret_key 或无需鉴权）。
	authz := func(c *gin.Context) {
		token := c.GetHeader("X-Server-Token")
		// <img src> / 下载链接等无法带请求头的场景，允许 ?token= 查询参数（令牌等价，不改安全模型）
		if token == "" {
			token = c.Query("token")
		}
		if !svc.AuthRequest(token) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "未授权，请携带正确的 X-Server-Token"})
			return
		}
		c.Next()
	}
	adminGroup := r.Group("")
	adminGroup.Use(authz)

	// 静态文件服务（上传文件、收款码）
	uploadDir := cfg.Upload.Dir
	if uploadDir == "" {
		uploadDir = "/data/uploads"
	}
	r.Static("/static", uploadDir)

	// 顾客扫码打印页（H5）与隔空打印页
	r.GET("/", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", mustAsset("customer.html"))
	})
	r.GET("/air/:code", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", mustAsset("air.html"))
	})
	// 内部扫码通道页（免付款直接打印；上传接口校验通道码）
	r.GET("/in/:code", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", mustAsset("internal.html"))
	})
	// 一机一码扫码入口（复用内部通道页，码即设备码）
	r.GET("/m/:code", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", mustAsset("internal.html"))
	})

	// 管理后台页面（页面公开，数据接口鉴权）
	r.GET("/admin", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", mustAsset("admin.html"))
	})
	r.GET("/index", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "/admin")
	})

	// 登录接口（公开）：校验 admin 账号密码，返回会话 token
	r.POST("/api/login", func(c *gin.Context) {
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		token, err := svc.Login(req.Username, req.Password)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"token": token}})
	})

	// 顾客页公开接口：读取收款码与提示语（不含单价/支付模式等设置）
	r.GET("/api/billing/public", func(c *gin.Context) {
		bs, err := svc.PublicBilling()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": bs})
	})

	// 顾客页公开接口：读取系统主题色（用于顾客端 UI 跟随系统配色）
	r.GET("/api/theme", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"color": svc.GetThemeColor()}})
	})

	// 顾客页公开接口：当前部署支持的格式（前端据此生成 accept，别让顾客选中必然失败的类型）
	r.GET("/api/support", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": svc.SupportInfo()})
	})

	// 顾客页公开接口：用户凭取件码确认付款（半自动对账，输入实付金额）
	r.POST("/api/pay/confirm", func(c *gin.Context) {
		var req struct {
			Code       string `json:"code"`
			Method     string `json:"method"`
			PaidAmount int    `json:"paid_amount"` // 实付金额（分）
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		match, err := svc.ConfirmPaymentByCode(req.Code, req.Method, req.PaidAmount)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"amount_match": match}})
	})

	// ---- 打印（官方接口）----
	r.POST("/print", func(c *gin.Context) {
		var req service.PrintRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		jobID, err := svc.Print(req)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"job_id": jobID}})
	})

	r.POST("/getPrinter", func(c *gin.Context) {
		opts, err := svc.ListPrinterOptions()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": opts})
	})

	// 自动发现局域网 IPP 打印机（管理接口，鉴权：暴露内网打印机 IP/型号）
	adminGroup.GET("/api/discover", func(c *gin.Context) {
		printers, err := svc.DiscoverPrinters()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": printers})
	})

	// ---- 上传 / 取件（官方接口）----
	r.GET("/upload/:code", func(c *gin.Context) {
		job, err := svc.GetByCode(c.Param("code"))
		if err != nil || job == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "取件码无效"})
			return
		}
		c.File(job.FilePath)
	})

	r.POST("/upload/single", func(c *gin.Context) {
		file, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少文件字段: " + err.Error()})
			return
		}
		f, err := file.Open()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 100<<20))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		copies, _ := strconv.Atoi(c.PostForm("copies"))
		urgent := c.PostForm("urgent") == "1" || c.PostForm("urgent") == "true"
		job, err := svc.UploadWithIPUrgent(file.Filename, data, c.PostForm("paper_size"), copies, c.ClientIP(), urgent)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": job})
	})

	r.POST("/upload/checkPin", func(c *gin.Context) {
		var req struct {
			Code string `json:"code"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		// 取件码只有 6 位数字，必须限流，否则可被脚本枚举出他人的订单
		ip := c.ClientIP()
		if err := svc.CheckCodeAttempt(ip); err != nil {
			c.JSON(http.StatusTooManyRequests, gin.H{"code": 0, "data": gin.H{"valid": false}, "error": err.Error()})
			return
		}
		job, err := svc.GetValidByCode(req.Code)
		hit := err == nil && job != nil
		svc.RecordCodeAttempt(ip, hit)
		if !hit {
			c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"valid": false}})
			return
		}
		// 只返回顾客需要的字段：绝不外泄 file_path（服务器绝对路径）与 client_ip（他人的网络位置）
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{
			"valid":      true,
			"filename":   job.Filename,
			"amount":     job.Amount,
			"pages":      job.Pages,
			"copies":     job.Copies,
			"paper_size": job.PaperSize,
			"pay_status": job.PayStatus,
			"status":     job.Status,
			"expires_at": svc.CodeExpiredAt(job),
		}})
	})

	r.POST("/upload/convert", func(c *gin.Context) {
		file, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少文件字段"})
			return
		}
		f, _ := file.Open()
		defer f.Close()
		data, _ := io.ReadAll(io.LimitReader(f, 100<<20))
		pdfData, err := svc.ConvertToPDF(data)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.Data(http.StatusOK, "application/pdf", pdfData)
	})

	// 凭取件码取件打印。未付款不放行；店主在后台用 /api/queue/:id/approve 强制放行（会留痕）。
	r.POST("/api/pickup", func(c *gin.Context) {
		var req struct {
			Code string `json:"code"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		ip := c.ClientIP()
		if err := svc.CheckCodeAttempt(ip); err != nil {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": err.Error()})
			return
		}
		err := svc.PrintByCode(req.Code)
		svc.RecordCodeAttempt(ip, err == nil || !strings.Contains(err.Error(), "取件码无效"))
		if err != nil {
			// 业务拒绝用 400，避免被当成服务端故障重试
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": "ok"})
	})

	// ---- 隔空打印（官方接口）----
	r.POST("/air/index", func(c *gin.Context) {
		var req struct {
			Code string `json:"code"`
		}
		_ = c.ShouldBindJSON(&req)
		sh, err := svc.GetShare(req.Code)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		sh.Password = "" // 不泄露口令
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": sh})
	})

	r.POST("/air/upload", func(c *gin.Context) {
		code := c.PostForm("code")
		password := c.PostForm("password")
		file, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少文件"})
			return
		}
		f, _ := file.Open()
		defer f.Close()
		data, _ := io.ReadAll(io.LimitReader(f, 100<<20))
		opts := &service.AirUploadOpts{
			Copies:    atoiDefault(c.PostForm("copies"), 0),
			Landscape: c.PostForm("landscape") == "1" || c.PostForm("landscape") == "true",
			Duplex:    c.PostForm("duplex") == "1" || c.PostForm("duplex") == "true",
			Color:     c.PostForm("color") == "1" || c.PostForm("color") == "true",
			PageRange: c.PostForm("page_range"),
			PaperSize: c.PostForm("paper_size"),
			Printer:   c.PostForm("printer"),
		}
		job, err := svc.AirUpload(code, password, data, file.Filename, opts)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"status": job.Status}})
	})

	r.POST("/air/pin", func(c *gin.Context) {
		var req struct {
			Code     string `json:"code"`
			Password string `json:"password"`
		}
		_ = c.ShouldBindJSON(&req)
		sh, err := svc.GetShare(req.Code)
		if err != nil || sh == nil {
			c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"valid": false}})
			return
		}
		valid := !sh.StatusPin || sh.Password == "" || sh.Password == req.Password
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"valid": valid}})
	})

	// 隔空分享管理（管理接口，鉴权）
	adminGroup.GET("/api/air/list", func(c *gin.Context) {
		page := atoiDefault(c.Query("page"), 1)
		limit := atoiDefault(c.Query("limit"), 12)
		keyword := c.Query("keyword")
		pageData, err := svc.ListShares(page, limit, keyword)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": pageData})
	})
	adminGroup.POST("/api/air/create", func(c *gin.Context) {
		var req service.AirShare
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		sh, err := svc.CreateShare(&req)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": sh})
	})
	adminGroup.POST("/api/air/edit", func(c *gin.Context) {
		var req struct {
			Code string           `json:"code"`
			Data service.AirShare `json:"data"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		sh, err := svc.EditShare(req.Code, &req.Data)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": sh})
	})
	adminGroup.POST("/api/air/delete", func(c *gin.Context) {
		var req struct {
			Code string `json:"code"`
		}
		_ = c.ShouldBindJSON(&req)
		if err := svc.DeleteShare(req.Code); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	adminGroup.POST("/api/air/batch-delete", func(c *gin.Context) {
		var req struct {
			Codes []string `json:"codes"`
		}
		_ = c.ShouldBindJSON(&req)
		if err := svc.RemoveShares(req.Codes); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	adminGroup.POST("/api/air/status", func(c *gin.Context) {
		var req struct {
			Code    string `json:"code"`
			Enabled bool   `json:"enabled"`
		}
		_ = c.ShouldBindJSON(&req)
		if err := svc.StatusShare(req.Code, req.Enabled); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	adminGroup.POST("/api/air/trend", func(c *gin.Context) {
		var req struct {
			Code  string `json:"code"`
			Start string `json:"start"`
			End   string `json:"end"`
		}
		_ = c.ShouldBindJSON(&req)
		trend, err := svc.TrendShare(req.Code, req.Start, req.End)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": trend})
	})

	// 设备信息（我的账户，管理接口，鉴权）
	adminGroup.GET("/api/device", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{
			"device_id":  cfg.Device.ID,
			"model":      cfg.Device.Model,
			"port":       cfg.Server.Port,
			"version":    config.Version,
			"edition":    "Lite",
			"public_url": cfg.Server.PublicURL,
			"data_dir":   cfg.Upload.Dir,
		}})
	})

	// ---- 账户管理（管理接口，鉴权）----
	adminGroup.GET("/api/account", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": svc.GetAccountInfo()})
	})
	adminGroup.POST("/api/account/password", func(c *gin.Context) {
		var req struct {
			OldPassword string `json:"old_password"`
			NewPassword string `json:"new_password"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		if err := svc.SetAdminPassword(req.OldPassword, req.NewPassword); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	adminGroup.POST("/api/account/secret", func(c *gin.Context) {
		key, err := svc.ResetSecretKey()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"secret_key": key}})
	})
	// 主题色设置（管理接口，鉴权）
	adminGroup.POST("/api/theme", func(c *gin.Context) {
		var req struct {
			Color string `json:"color"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		if err := svc.SetThemeColor(req.Color); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// ---- 模板打印（管理接口，鉴权）----
	adminGroup.GET("/api/templates", func(c *gin.Context) {
		list, err := svc.TemplateList()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if list == nil {
			list = []*pdf.Template{}
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": list})
	})
	adminGroup.POST("/api/templates", func(c *gin.Context) {
		var t pdf.Template
		if err := c.ShouldBindJSON(&t); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		saved, err := svc.SaveTemplate(&t)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": saved})
	})
	adminGroup.DELETE("/api/templates/:id", func(c *gin.Context) {
		if err := svc.DeleteTemplate(c.Param("id")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	// 模板预览图（JPEG），供后台画布与打印核对；page 为 0 起页码
	adminGroup.POST("/api/templates/preview", func(c *gin.Context) {
		var req struct {
			Template   *pdf.Template  `json:"template"`
			TemplateID string         `json:"template_id"`
			Data       map[string]any `json:"data"`
			MaxWidth   int            `json:"max_width"`
			Page       int            `json:"page"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		tpl := req.Template
		if tpl == nil {
			t, err := svc.GetTemplate(req.TemplateID)
			if err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
				return
			}
			tpl = t
		}
		img, err := svc.TemplatePreview(tpl, req.Data, req.MaxWidth, req.Page)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.Data(http.StatusOK, "image/jpeg", img)
	})
	// 二维码 / 条码生成器预览：与打印同一渲染链路（BuildCodeImage → renderField），
	// 前端不另引 JS 码库，避免「预览能扫、打出来扫不出」。
	adminGroup.POST("/api/templates/code-preview", func(c *gin.Context) {
		var req struct {
			Kind    string  `json:"kind"`
			Content string  `json:"content"`
			Width   float64 `json:"width"`
			Height  float64 `json:"height"`
			DPI     float64 `json:"dpi"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		if strings.TrimSpace(req.Content) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "内容不能为空"})
			return
		}
		img, err := pdf.BuildCodeImage(req.Kind, req.Content, req.Width, req.Height, req.DPI)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.Data(http.StatusOK, "image/jpeg", img)
	})
	// 模板导出 PDF（返回 PDF 附件，供预览弹窗「导出 PDF」）
	adminGroup.POST("/api/templates/export-pdf", func(c *gin.Context) {
		var req struct {
			Template   *pdf.Template  `json:"template"`
			TemplateID string         `json:"template_id"`
			Data       map[string]any `json:"data"`
			DPI        float64        `json:"dpi"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		tpl := req.Template
		if tpl == nil {
			t, err := svc.GetTemplate(req.TemplateID)
			if err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
				return
			}
			tpl = t
		}
		dpi := req.DPI
		if dpi <= 0 {
			dpi = 200
		}
		out, _, err := svc.RenderTemplatePDF(tpl, req.Data, dpi)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		filename := tpl.Name + ".pdf"
		c.Header("Content-Disposition", `attachment; filename="`+url.PathEscape(filename)+`"`)
		c.Data(http.StatusOK, "application/pdf", out)
	})
	// 执行模板打印
	adminGroup.POST("/api/templates/print", func(c *gin.Context) {
		var req service.TemplatePrintRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		res, err := svc.TemplatePrint(req)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "data": res})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": res})
	})
	// 模板打印字体状态
	adminGroup.GET("/api/templates/font", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": service.TemplateFontInfo()})
	})

	// ---- 模板导入 / 导出 ----
	// 导出：?ids=a,b 指定模板（为空导出全部），?records=1 连带打印数据
	adminGroup.GET("/api/templates/export", func(c *gin.Context) {
		var ids []string
		for _, v := range strings.Split(c.Query("ids"), ",") {
			if v = strings.TrimSpace(v); v != "" {
				ids = append(ids, v)
			}
		}
		withRecords := c.Query("records") == "1" || c.Query("records") == "true"
		pkg, err := svc.ExportTemplates(ids, withRecords)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.Header("Content-Disposition", `attachment; filename="printbox-templates.json"`)
		c.JSON(http.StatusOK, pkg)
	})
	// 导入：请求体为导出包 JSON；?rename=1 时同名模板自动改名
	adminGroup.POST("/api/templates/import", func(c *gin.Context) {
		var pkg service.TemplatePackage
		if err := c.ShouldBindJSON(&pkg); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "文件格式错误，请上传本系统导出的模板文件"})
			return
		}
		rename := c.Query("rename") == "1" || c.Query("rename") == "true"
		list, err := svc.ImportTemplates(&pkg, rename)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"count": len(list), "templates": list}})
	})

	// ---- 模板打印数据（记录）----
	adminGroup.GET("/api/template-records", func(c *gin.Context) {
		list, err := svc.TemplateRecordList(c.Query("template_id"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if list == nil {
			list = []*store.TemplateRecord{}
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": list})
	})
	adminGroup.GET("/api/template-records/count", func(c *gin.Context) {
		m, err := svc.TemplateRecordCount()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": m})
	})
	adminGroup.POST("/api/template-records", func(c *gin.Context) {
		var in service.TemplateRecordInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		rec, err := svc.SaveTemplateRecord(in)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": rec})
	})
	adminGroup.DELETE("/api/template-records/:id", func(c *gin.Context) {
		if err := svc.DeleteTemplateRecord(c.Param("id")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	// 批量删除：{"ids":["rec_x","rec_y"]}
	adminGroup.POST("/api/template-records/batch-delete", func(c *gin.Context) {
		var req struct {
			IDs []string `json:"ids"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		if err := svc.DeleteTemplateRecords(req.IDs); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"deleted": len(req.IDs)}})
	})
	// 批量打印：{"ids":["rec_x"],"copies":1,"printer":"","dpi":200}
	adminGroup.POST("/api/template-records/print", func(c *gin.Context) {
		var req service.TemplateRecordPrintRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		res, err := svc.PrintTemplateRecords(req)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": res})
	})

	// ---- 外观偏好（语言 / 字号 / 昼夜模式 / 主题色）----
	// 公开读取：登录页与顾客端也需要按店铺配色/昼夜模式渲染。
	r.GET("/api/appearance", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": svc.GetAppearance()})
	})
	adminGroup.POST("/api/appearance", func(c *gin.Context) {
		var req struct {
			Lang     string `json:"lang"`
			FontSize string `json:"font_size"`
			Dark     *bool  `json:"dark"` // 指针：区分「未提供」与「显式 false」
			Theme    string `json:"theme"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		a := &service.Appearance{Lang: req.Lang, FontSize: req.FontSize, Theme: req.Theme}
		if req.Dark != nil {
			a.SetDarkProvided(*req.Dark)
		}
		saved, err := svc.SaveAppearance(a)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": saved})
	})

	// ---- 扩展：记账 / 设备 / 设置（管理接口，鉴权）----
	adminGroup.GET("/api/summary", func(c *gin.Context) {
		sm, err := svc.Summary()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": sm})
	})

	// 首页统计图表（趋势 / 打印机使用 / 打印方式）
	adminGroup.GET("/api/stats", func(c *gin.Context) {
		days := 15
		if v := c.Query("days"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				days = n
			}
		}
		st, err := svc.Stats(days)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": st})
	})

	adminGroup.GET("/api/orders", func(c *gin.Context) {
		orders, err := svc.ListOrders(c.Query("pay_status"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": orders})
	})

	adminGroup.POST("/api/orders/:id/paid", func(c *gin.Context) {
		_ = svc.MarkPaid(c.Param("id"), c.PostForm("method"))
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.POST("/api/orders/:id/confirm", func(c *gin.Context) {
		_ = svc.ConfirmPayment(c.Param("id"), c.PostForm("method"))
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.POST("/api/orders/:id/refund", func(c *gin.Context) {
		refund := c.PostForm("refund") == "true" || c.PostForm("refund") == "1"
		if err := svc.SetRefund(c.Param("id"), refund); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.POST("/api/orders/:id/remark", func(c *gin.Context) {
		if err := svc.SetRemark(c.Param("id"), c.PostForm("remark")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// 订单原文件下载（需 X-Server-Token，返回落盘文件，原始文件名回填 Content-Disposition）。
	adminGroup.GET("/api/orders/:id/download", func(c *gin.Context) {
		job, err := svc.GetOrder(c.Param("id"))
		if err != nil || job == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "订单不存在"})
			return
		}
		if job.FilePath == "" {
			c.JSON(http.StatusNotFound, gin.H{"error": "该订单无文件"})
			return
		}
		if _, err := os.Stat(job.FilePath); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "文件不存在或已被清理"})
			return
		}
		c.FileAttachment(job.FilePath, job.Filename)
	})

	// ---- 计价打印（打印机器 + 拖拽计价 + 记录）----
	adminGroup.GET("/api/price-machines", func(c *gin.Context) {
		list, err := svc.ListPriceMachines()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": list})
	})
	adminGroup.POST("/api/price-machines", func(c *gin.Context) {
		var list []*store.PriceMachine
		if err := c.ShouldBindJSON(&list); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		if err := svc.SavePriceMachines(list); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	adminGroup.GET("/api/price-records", func(c *gin.Context) {
		list, err := svc.ListPriceRecords()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": list})
	})
	adminGroup.POST("/api/priced/print", func(c *gin.Context) {
		var req service.PricedPrintRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		rec, err := svc.PricedPrint(req)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": rec})
	})

	adminGroup.GET("/api/devices", func(c *gin.Context) {
		devs, _ := svc.ListDevices()
		banned, _ := svc.ListBanned()
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"devices": devs, "banned": banned}})
	})

	adminGroup.POST("/api/devices/ban", func(c *gin.Context) {
		_ = svc.BanDevice(c.PostForm("ip"))
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.POST("/api/devices/activate", func(c *gin.Context) {
		_ = svc.ActivateDevice(c.PostForm("ip"))
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.POST("/api/devices/update", func(c *gin.Context) {
		ip := c.PostForm("ip")
		devNo := c.PostForm("dev_no")
		remark := c.PostForm("remark")
		if err := svc.UpdateDevice(ip, devNo, remark); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.GET("/api/billing", func(c *gin.Context) {
		bs, err := svc.GetBillingSettings()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": bs})
	})

	adminGroup.POST("/api/billing", func(c *gin.Context) {
		var bs service.BillingSettings
		if err := c.ShouldBindJSON(&bs); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := svc.SaveBillingSettings(&bs); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// 收款码上传（管理接口，鉴权）
	adminGroup.POST("/api/billing/qr", func(c *gin.Context) {
		file, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少文件"})
			return
		}
		f, _ := file.Open()
		defer f.Close()
		data, _ := io.ReadAll(io.LimitReader(f, 20<<20))
		path, err := svc.SaveImage(file.Filename, data)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"path": path}})
	})

	// ---- 计价项（管理接口，鉴权）----
	adminGroup.GET("/api/calcitems", func(c *gin.Context) {
		items, err := svc.ListCalcItems()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": items})
	})

	adminGroup.POST("/api/calcitems", func(c *gin.Context) {
		var item store.CalculateItem
		if err := c.ShouldBindJSON(&item); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := svc.SaveCalcItem(&item); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.DELETE("/api/calcitems/:id", func(c *gin.Context) {
		if err := svc.RemoveCalcItem(c.Param("id")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// ---- 店铺信息 + 一机一码（管理接口，鉴权）----
	adminGroup.GET("/api/shop", func(c *gin.Context) {
		info, err := svc.GetShopInfo()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		machines, _ := svc.ListMachines()
		ov, _ := svc.ShopOverview()
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"shop": info, "machines": machines, "overview": ov, "papers": svc.ListPaperSpecs()}})
	})

	// 查询指定打印机支持的纸张（IPP Get-Printer-Attributes，失败回退内置表）
	adminGroup.GET("/api/shop/printer-papers", func(c *gin.Context) {
		papers, source := svc.PrinterPapers(c.Query("printer"))
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"papers": papers, "source": source}})
	})

	adminGroup.GET("/api/shop/overview", func(c *gin.Context) {
		ov, err := svc.ShopOverview()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": ov})
	})

	adminGroup.GET("/api/shop/today", func(c *gin.Context) {
		st, err := svc.ShopToday()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": st})
	})

	adminGroup.GET("/api/shop/trend", func(c *gin.Context) {
		days := 7
		if v := c.Query("days"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				days = n
			}
		}
		tr, err := svc.ShopTrend(days)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": tr})
	})

	adminGroup.POST("/api/shop/status", func(c *gin.Context) {
		open := c.PostForm("open") == "true" || c.PostForm("open") == "1"
		if err := svc.ToggleShopStatus(open); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// 店招图片上传（logo/banner），复用 SaveImage。
	adminGroup.POST("/api/shop/image", func(c *gin.Context) {
		file, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少文件"})
			return
		}
		f, _ := file.Open()
		defer f.Close()
		data, _ := io.ReadAll(io.LimitReader(f, 20<<20))
		path, err := svc.SaveImage(file.Filename, data)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"url": path}})
	})

	adminGroup.POST("/api/shop", func(c *gin.Context) {
		var info store.ShopInfo
		if err := c.ShouldBindJSON(&info); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := svc.SaveShopInfo(&info); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": info})
	})

	adminGroup.POST("/api/shop/machines", func(c *gin.Context) {
		var m store.Machine
		if err := c.ShouldBindJSON(&m); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := svc.SaveMachine(&m); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.DELETE("/api/shop/machines/:id", func(c *gin.Context) {
		if err := svc.RemoveMachine(c.Param("id")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	adminGroup.POST("/api/shop/machines/:id/toggle", func(c *gin.Context) {
		enabled := c.PostForm("enabled") == "true" || c.PostForm("enabled") == "1"
		if err := svc.ToggleMachine(c.Param("id"), enabled); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// ---- 打印机管理（管理接口，鉴权）----
	adminGroup.GET("/api/printers", func(c *gin.Context) {
		list, err := svc.ListManagedPrinters()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": list})
	})
	adminGroup.GET("/api/printers/status", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": svc.PrinterStatuses()})
	})
	adminGroup.POST("/api/printers", func(c *gin.Context) {
		var p store.Printer
		if err := c.ShouldBindJSON(&p); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		if err := svc.SavePrinter(&p); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	adminGroup.POST("/api/printers/:id/toggle", func(c *gin.Context) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		_ = c.ShouldBindJSON(&req)
		if err := svc.SetPrinterEnabled(c.Param("id"), req.Enabled); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	adminGroup.DELETE("/api/printers/:id", func(c *gin.Context) {
		if err := svc.DeletePrinter(c.Param("id")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	// 打印测试页
	adminGroup.POST("/api/printers/:id/test", func(c *gin.Context) {
		if err := svc.PrintTestPage(c.Param("id")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// ---- 文档存储管理（管理接口，鉴权）----
	adminGroup.GET("/api/storage", func(c *gin.Context) {
		info, err := svc.GetStorageInfo()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": info})
	})
	adminGroup.POST("/api/storage/cleanup", func(c *gin.Context) {
		var req struct {
			OlderThan int `json:"older_than"` // 分钟，<=0 清空全部
		}
		_ = c.ShouldBindJSON(&req)
		count, freed, err := svc.CleanupStorage(req.OlderThan)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"deleted": count, "freed": freed}})
	})
	adminGroup.DELETE("/api/storage/file", func(c *gin.Context) {
		if err := svc.DeleteStorageFile(c.Query("name")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// ---- 打印队列管理（管理接口，鉴权）----
	// 与打印日志合并：status 过滤 pending/printed/failed/rejected。
	adminGroup.GET("/api/queue", func(c *gin.Context) {
		list, err := svc.QueueList(c.Query("pay_status"), c.Query("status"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": list})
	})
	// 允许打印（待审核/失败的任务立即打印）
	adminGroup.POST("/api/queue/:id/approve", func(c *gin.Context) {
		if err := svc.ApproveJob(c.Param("id")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	// 拒绝打印
	adminGroup.POST("/api/queue/:id/reject", func(c *gin.Context) {
		if err := svc.RejectJob(c.Param("id")); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	// 后台改价（审核时手动调整金额，单位：分）
	adminGroup.POST("/api/queue/:id/price", func(c *gin.Context) {
		var req struct {
			Amount int `json:"amount"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		if err := svc.UpdateJobPrice(c.Param("id"), req.Amount); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	// 加急提醒：待处理且未提醒过的加急单数量（店主端轮询）
	adminGroup.GET("/api/queue/urgent", func(c *gin.Context) {
		n, err := svc.UrgentPendingCount()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		list, _ := svc.QueueList("", "pending")
		items := make([]gin.H, 0, n)
		for _, j := range list {
			if j.Urgent && !j.UrgentSeen {
				items = append(items, gin.H{"id": j.ID, "code": j.Code, "file": j.Filename, "created_at": j.CreatedAt})
			}
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"count": n, "items": items}})
	})
	// 加急提醒已读（ids 为空表示全部已读）
	adminGroup.POST("/api/queue/urgent/ack", func(c *gin.Context) {
		var req struct {
			IDs []string `json:"ids"`
		}
		_ = c.ShouldBindJSON(&req)
		if err := svc.AckUrgent(req.IDs); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// 设置/取消加急标记
	adminGroup.POST("/api/queue/:id/urgent", func(c *gin.Context) {
		urgent := c.PostForm("urgent") == "true" || c.PostForm("urgent") == "1"
		if err := svc.SetJobUrgent(c.Param("id"), urgent); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})

	// ---- 队列 / 内部通道设置（管理接口，鉴权）----
	adminGroup.GET("/api/queue/settings", func(c *gin.Context) {
		qs, err := svc.GetQueueSettings()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": qs})
	})
	adminGroup.POST("/api/queue/settings", func(c *gin.Context) {
		var qs service.QueueSettings
		if err := c.ShouldBindJSON(&qs); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
			return
		}
		if err := svc.SaveQueueSettings(&qs); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0})
	})
	adminGroup.POST("/api/queue/settings/reset-code", func(c *gin.Context) {
		code, err := svc.ResetInternalCode()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"internal_code": code}})
	})

	// ---- 内部扫码通道（公开接口，靠通道码校验）----
	r.POST("/api/internal/upload", func(c *gin.Context) {
		code := c.PostForm("code")
		file, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少文件"})
			return
		}
		f, err := file.Open()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 100<<20))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		copies, _ := strconv.Atoi(c.PostForm("copies"))
		job, err := svc.InternalUpload(code, file.Filename, data, c.PostForm("paper_size"), copies, c.PostForm("printer"))
		if err != nil {
			// 上传已入队（打印失败可重试）时返回 200 + job，让页面提示可重试
			if job != nil {
				c.JSON(http.StatusOK, gin.H{"code": 1, "data": job, "error": err.Error()})
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": job})
	})

	// ---- 二维码生成（管理接口，鉴权）----
	// 用于自助打印页二维码、隔空分享二维码等。content 为二维码指向的 URL。
	adminGroup.GET("/api/qr", func(c *gin.Context) {
		content := c.Query("content")
		if content == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 content 参数"})
			return
		}
		png, err := svc.GenerateQRCode(content)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.Data(http.StatusOK, "image/png", png)
	})

	return r
}

// atoiDefault 解析整数字符串，失败时返回默认值。
func atoiDefault(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// mustAsset 读取内嵌前端页面。
func mustAsset(name string) []byte {
	data, err := web.Asset(name)
	if err != nil {
		return []byte("页面缺失: " + name)
	}
	return data
}
