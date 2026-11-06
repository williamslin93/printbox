// Package store 负责 SQLite 持久化：打印任务/订单、记账、系统设置。
// 使用 modernc.org/sqlite（纯 Go 实现），交叉编译 arm64 无需 CGO。
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

// Job 打印任务兼订单（记账）记录。
type Job struct {
	ID         string `json:"id"`
	Code       string `json:"code"`      // 6 位取件码
	Filename   string `json:"filename"`  // 原始文件名
	FilePath   string `json:"file_path"` // 落盘路径
	Status     string `json:"status"`    // pending/printed/failed/rejected
	Printer    string `json:"printer"`
	Copies     int    `json:"copies"`
	PaperSize  string `json:"paper_size"`
	Amount     int    `json:"amount"`      // 金额，单位：分
	PayStatus  string `json:"pay_status"`  // unpaid/paid/confirmed
	PayMethod  string `json:"pay_method"`  // wechat/alipay/cash/internal/interface/air
	PaidAmount int    `json:"paid_amount"` // 用户确认的实付金额，单位：分（半自动对账用）
	Color      bool   `json:"color"`       // 彩色（false=黑白）
	Duplex     bool   `json:"duplex"`      // 双面
	Landscape  bool   `json:"landscape"`   // 横版
	Refund     bool   `json:"refund"`      // 是否已退款
	Remark     string `json:"remark"`      // 订单备注
	Template   string `json:"template"`    // 打印模板名（空=无模板）
	PageRange  string `json:"page_range"`  // 页码范围，如 "1-3"
	ClientIP   string `json:"client_ip"`   // 上传客户端 IP
	Urgent     bool   `json:"urgent"`      // 是否加急单
	UrgentSeen bool   `json:"-"`           // 店主是否已收到加急提醒（内部字段，不对外输出）
	Pages      int    `json:"pages"`       // 文档页数（一份的页数，计费基数，1 起）
	CreatedAt  int64  `json:"created_at"`
	PrintedAt  int64  `json:"printed_at"`
}

// Summary 记账统计。
type Summary struct {
	TodayIncome   int `json:"today_income"`
	MonthIncome   int `json:"month_income"`
	TotalIncome   int `json:"total_income"`
	TodayOrders   int `json:"today_orders"`
	MonthOrders   int `json:"month_orders"`
	PendingVerify int `json:"pending_verify"` // 已支付待对账
}

// Printer 物理打印机（保存/管理）。
type Printer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Host    string `json:"host"`
	IP      string `json:"ip"`
	Port    int    `json:"port"`
	Scheme  string `json:"scheme"`
	Queue   string `json:"queue"`
	Model   string `json:"model"`
	Enabled bool   `json:"enabled"`
	Remark  string `json:"remark"`
}

const schema = `
CREATE TABLE IF NOT EXISTS jobs (
	id TEXT PRIMARY KEY,
	code TEXT,
	filename TEXT,
	file_path TEXT,
	status TEXT DEFAULT 'pending',
	printer TEXT DEFAULT '',
	copies INTEGER DEFAULT 1,
	paper_size TEXT DEFAULT 'A4',
	amount INTEGER DEFAULT 0,
	pay_status TEXT DEFAULT 'unpaid',
	pay_method TEXT DEFAULT '',
	paid_amount INTEGER DEFAULT 0,
	color INTEGER DEFAULT 0,
	duplex INTEGER DEFAULT 0,
	landscape INTEGER DEFAULT 0,
	refund INTEGER DEFAULT 0,
	remark TEXT DEFAULT '',
	template TEXT DEFAULT '',
	page_range TEXT DEFAULT '',
	client_ip TEXT DEFAULT '',
	urgent INTEGER DEFAULT 0,
	urgent_seen INTEGER DEFAULT 0,
	pages INTEGER DEFAULT 1,
	created_at INTEGER,
	printed_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_jobs_code ON jobs(code);
CREATE INDEX IF NOT EXISTS idx_jobs_created ON jobs(created_at);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT
);

CREATE TABLE IF NOT EXISTS printers (
	id TEXT PRIMARY KEY,
	name TEXT,
	host TEXT DEFAULT '',
	ip TEXT DEFAULT '',
	port INTEGER DEFAULT 631,
	scheme TEXT DEFAULT 'ipp',
	queue TEXT DEFAULT '',
	model TEXT DEFAULT '',
	enabled INTEGER DEFAULT 1,
	remark TEXT DEFAULT '',
	created_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_printers_enabled ON printers(enabled);

CREATE TABLE IF NOT EXISTS template_records (
	id TEXT PRIMARY KEY,
	template_id TEXT,
	title TEXT DEFAULT '',
	data TEXT DEFAULT '{}',
	copies INTEGER DEFAULT 1,
	created_at INTEGER,
	updated_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_tpl_records_tpl ON template_records(template_id);
CREATE INDEX IF NOT EXISTS idx_tpl_records_updated ON template_records(updated_at);`

// Open 打开（或创建）数据库并初始化表结构。
func Open(path string) (*Store, error) {
	if path == "" {
		path = "/data/printbox.db"
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("初始化表结构失败: %w", err)
	}
	// 迁移：旧库补列（列已存在则忽略）
	for _, col := range []string{
		"paid_amount INTEGER DEFAULT 0",
		"color INTEGER DEFAULT 0",
		"duplex INTEGER DEFAULT 0",
		"landscape INTEGER DEFAULT 0",
		"refund INTEGER DEFAULT 0",
		"remark TEXT DEFAULT ''",
		"template TEXT DEFAULT ''",
		"page_range TEXT DEFAULT ''",
		"client_ip TEXT DEFAULT ''",
		"urgent INTEGER DEFAULT 0",
		"urgent_seen INTEGER DEFAULT 0",
		"pages INTEGER DEFAULT 1",
	} {
		_, _ = db.Exec(`ALTER TABLE jobs ADD COLUMN ` + col)
	}
	// 迁移：模板打印数据补「份数」列（旧库默认 1 份）
	_, _ = db.Exec(`ALTER TABLE template_records ADD COLUMN copies INTEGER DEFAULT 1`)
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Query / QueryRow 暴露底层查询（供统计等只读场景使用）。
func (s *Store) Query(query string, args ...any) (*sql.Rows, error) {
	return s.db.Query(query, args...)
}

func (s *Store) QueryRow(query string, args ...any) *sql.Row {
	return s.db.QueryRow(query, args...)
}

// ---- 任务/订单 ----

const jobCols = `id,code,filename,file_path,status,printer,copies,paper_size,amount,pay_status,pay_method,paid_amount,color,duplex,landscape,refund,remark,template,page_range,client_ip,urgent,urgent_seen,pages,created_at,printed_at`

func (s *Store) CreateJob(j *Job) error {
	if j.CreatedAt == 0 {
		j.CreatedAt = time.Now().Unix()
	}
	if j.Pages <= 0 {
		j.Pages = 1
	}
	_, err := s.db.Exec(`INSERT INTO jobs
		(id, code, filename, file_path, status, printer, copies, paper_size, amount, pay_status, pay_method, paid_amount, color, duplex, landscape, refund, remark, template, page_range, client_ip, urgent, urgent_seen, pages, created_at, printed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.Code, j.Filename, j.FilePath, j.Status, j.Printer,
		j.Copies, j.PaperSize, j.Amount, j.PayStatus, j.PayMethod, j.PaidAmount,
		b2i(j.Color), b2i(j.Duplex), b2i(j.Landscape), b2i(j.Refund), j.Remark,
		j.Template, j.PageRange, j.ClientIP, b2i(j.Urgent), b2i(j.UrgentSeen), j.Pages, j.CreatedAt, j.PrintedAt)
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) GetJob(id string) (*Job, error) {
	return scanJob(s.db.QueryRow(`SELECT `+jobCols+` FROM jobs WHERE id=?`, id))
}

func (s *Store) GetJobByCode(code string) (*Job, error) {
	return scanJob(s.db.QueryRow(`SELECT `+jobCols+` FROM jobs WHERE code=?`, code))
}

// ListJobs 按时间倒序列出任务。payStatus/status 均为可选过滤（空串表示不过滤）。
// status 可取 pending/printed/failed/rejected。
func (s *Store) ListJobs(payStatus, status string, limit int) ([]*Job, error) {
	q := `SELECT ` + jobCols + ` FROM jobs`
	var args []any
	var conds []string
	if payStatus != "" {
		conds = append(conds, "pay_status=?")
		args = append(args, payStatus)
	}
	if status != "" {
		conds = append(conds, "status=?")
		args = append(args, status)
	}
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	if limit <= 0 {
		limit = 200
	}
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Job
	for rows.Next() {
		j := &Job{}
		if err := rows.Scan(&j.ID, &j.Code, &j.Filename, &j.FilePath, &j.Status, &j.Printer, &j.Copies, &j.PaperSize, &j.Amount, &j.PayStatus, &j.PayMethod, &j.PaidAmount, &j.Color, &j.Duplex, &j.Landscape, &j.Refund, &j.Remark, &j.Template, &j.PageRange, &j.ClientIP, &j.Urgent, &j.UrgentSeen, &j.Pages, &j.CreatedAt, &j.PrintedAt); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) UpdateJobStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE jobs SET status=? WHERE id=?`, status, id)
	return err
}

func (s *Store) MarkPrinted(id string) error {
	_, err := s.db.Exec(`UPDATE jobs SET status='printed', printed_at=? WHERE id=?`, time.Now().Unix(), id)
	return err
}

func (s *Store) SetPayStatus(id, status, method string) error {
	_, err := s.db.Exec(`UPDATE jobs SET pay_status=?, pay_method=? WHERE id=?`, status, method, id)
	return err
}

// SetPaidAmount 记录用户确认的实付金额并标记为已支付（待对账）。
func (s *Store) SetPaidAmount(id, method string, paidAmount int) error {
	_, err := s.db.Exec(`UPDATE jobs SET pay_status='paid', pay_method=?, paid_amount=? WHERE id=?`, method, paidAmount, id)
	return err
}

// SetRefund 标记订单退款状态。
func (s *Store) SetRefund(id string, refund bool) error {
	_, err := s.db.Exec(`UPDATE jobs SET refund=? WHERE id=?`, b2i(refund), id)
	return err
}

// SetRemark 设置订单备注。
func (s *Store) SetRemark(id, remark string) error {
	_, err := s.db.Exec(`UPDATE jobs SET remark=? WHERE id=?`, remark, id)
	return err
}

// UpdateJobAmount 后台改价：修改订单金额（分）。可同时更新加急标记。
// MarkUrgentSeen 标记加急提醒已送达（避免重复提醒）。
func (s *Store) MarkUrgentSeen(id string) error {
	_, err := s.db.Exec(`UPDATE jobs SET urgent_seen=1 WHERE id=?`, id)
	return err
}

func (s *Store) UpdateJobAmount(id string, amount int) error {
	_, err := s.db.Exec(`UPDATE jobs SET amount=? WHERE id=?`, amount, id)
	return err
}

// SetUrgent 设置订单加急标记。
func (s *Store) SetUrgent(id string, urgent bool) error {
	_, err := s.db.Exec(`UPDATE jobs SET urgent=? WHERE id=?`, b2i(urgent), id)
	return err
}

// ---- 系统设置 ----

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func (s *Store) GetSetting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// ListSettingsByPrefix 返回所有指定前缀的设置（不含前缀）。
func (s *Store) ListSettingsByPrefix(prefix string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings WHERE key LIKE ?`, prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k[len(prefix):]] = v
	}
	return out, rows.Err()
}

// DeleteSetting 删除指定设置。
func (s *Store) DeleteSetting(key string) error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, key)
	return err
}

// SetJSONSetting 将结构体以 JSON 形式存入设置。
func (s *Store) SetJSONSetting(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SetSetting(key, string(b))
}

func (s *Store) GetJSONSetting(key string, out any) error {
	v, err := s.GetSetting(key)
	if err != nil || v == "" {
		return err
	}
	return json.Unmarshal([]byte(v), out)
}

// ---- 统计 ----

func (s *Store) Summary() (*Summary, error) {
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Unix()

	sm := &Summary{}
	// 收入按"已支付/已确认"统计
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM jobs WHERE created_at>=? AND pay_status IN ('paid','confirmed')`, todayStart).Scan(&sm.TodayIncome); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM jobs WHERE created_at>=? AND pay_status IN ('paid','confirmed')`, monthStart).Scan(&sm.MonthIncome); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM jobs WHERE pay_status IN ('paid','confirmed')`).Scan(&sm.TotalIncome); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE created_at>=?`, todayStart).Scan(&sm.TodayOrders); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE created_at>=?`, monthStart).Scan(&sm.MonthOrders); err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE pay_status='paid'`).Scan(&sm.PendingVerify); err != nil {
		return nil, err
	}
	return sm, nil
}

func scanJob(row *sql.Row) (*Job, error) {
	j := &Job{}
	err := row.Scan(&j.ID, &j.Code, &j.Filename, &j.FilePath, &j.Status, &j.Printer, &j.Copies, &j.PaperSize, &j.Amount, &j.PayStatus, &j.PayMethod, &j.PaidAmount, &j.Color, &j.Duplex, &j.Landscape, &j.Refund, &j.Remark, &j.Template, &j.PageRange, &j.ClientIP, &j.Urgent, &j.UrgentSeen, &j.Pages, &j.CreatedAt, &j.PrintedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return j, nil
}

// ---- 打印机 ----

const printerCols = `id,name,host,ip,port,scheme,queue,model,enabled,remark`

func scanPrinter(row interface{ Scan(...any) error }) (*Printer, error) {
	p := &Printer{}
	var enabled int
	if err := row.Scan(&p.ID, &p.Name, &p.Host, &p.IP, &p.Port, &p.Scheme, &p.Queue, &p.Model, &enabled, &p.Remark); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	p.Enabled = enabled != 0
	return p, nil
}

// UpsertPrinter 新增或更新打印机（按 id 去重）。
func (s *Store) UpsertPrinter(p *Printer) error {
	if p.ID == "" {
		p.ID = p.Name + "@" + p.IP
	}
	_, err := s.db.Exec(`INSERT INTO printers (id,name,host,ip,port,scheme,queue,model,enabled,remark,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,host=excluded.host,ip=excluded.ip,port=excluded.port,scheme=excluded.scheme,queue=excluded.queue,model=excluded.model,remark=excluded.remark`,
		p.ID, p.Name, p.Host, p.IP, p.Port, p.Scheme, p.Queue, p.Model, p.Enabled, p.Remark, time.Now().Unix())
	return err
}

// ListPrinters 列出所有打印机。
func (s *Store) ListPrinters() ([]*Printer, error) {
	rows, err := s.db.Query(`SELECT ` + printerCols + ` FROM printers ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Printer
	for rows.Next() {
		p, err := scanPrinter(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if out == nil {
		out = []*Printer{}
	}
	return out, rows.Err()
}

// GetPrinter 按 id 查询打印机。
func (s *Store) GetPrinter(id string) (*Printer, error) {
	return scanPrinter(s.db.QueryRow(`SELECT `+printerCols+` FROM printers WHERE id=?`, id))
}

// SetPrinterEnabled 启用/禁用打印机。
func (s *Store) SetPrinterEnabled(id string, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE printers SET enabled=? WHERE id=?`, v, id)
	return err
}

// DeletePrinter 删除打印机。
func (s *Store) DeletePrinter(id string) error {
	_, err := s.db.Exec(`DELETE FROM printers WHERE id=?`, id)
	return err
}

// ---- 计价项 / 店铺信息（本地单机，JSON 存储于 settings） ----

// CalculateItem 计价项：按纸张/颜色/单双面组合定价。
type CalculateItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`       // 计价项名称，如"黑白 A4 单面"
	Paper    string `json:"paper"`      // 纸张规格，空=任意
	Color    int    `json:"color"`      // 0=黑白 1=彩色 -1=任意
	Duplex   int    `json:"duplex"`     // 0=单面 1=双面 -1=任意
	Price    int    `json:"price"`      // 单价，单位：分/页
	Enabled  bool   `json:"enabled"`    // 是否启用
	Sort     int    `json:"sort"`       // 排序
}

// DocPaper 文档打印纸张计价（复刻原版店铺设置）。
type DocPaper struct {
	Show              bool    `json:"show"`                 // 是否上架
	Name              string  `json:"name"`                 // 系统纸张名
	Label             string  `json:"label"`                // 自定义纸张名称
	Width             float64 `json:"width"`                // 宽 mm
	Height            float64 `json:"height"`               // 高 mm
	BlackStatus       int     `json:"black_status"`         // 黑白单面开关 1/0
	BlackPrice        float64 `json:"black_price"`          // 黑白单面价（元/张）
	BlackDuplexStatus int     `json:"black_duplex_status"`  // 黑白双面开关
	BlackDuplexPrice  float64 `json:"black_duplex_price"`   // 黑白双面价
	ColorStatus       int     `json:"color_status"`         // 彩色单面开关
	ColorPrice        float64 `json:"color_price"`          // 彩色单面价
	ColorDuplexStatus int     `json:"color_duplex_status"`  // 彩色双面开关
	ColorDuplexPrice  float64 `json:"color_duplex_price"`   // 彩色双面价
}

// PhotoPaper 照片打印纸张计价。
type PhotoPaper struct {
	Show       bool    `json:"show"`        // 是否上架
	Name       string  `json:"name"`        // 系统纸张名
	Label      string  `json:"label"`       // 自定义纸张名称
	Width      float64 `json:"width"`       // 宽 mm
	Height     float64 `json:"height"`      // 高 mm
	ColorPrice float64 `json:"color_price"` // 彩色价（元/张）
}

// ShopInfo 店铺信息（自助打印商户侧，复刻原版 self/config + self/data）。
type ShopInfo struct {
	Name    string `json:"name"`     // 店铺名称
	Address string `json:"address"`  // 店铺地址（详细地址）
	Province string `json:"province"` // 省
	City    string `json:"city"`      // 市
	Area    string `json:"area"`      // 区县
	Lat     string `json:"lat"`       // 纬度
	Lng     string `json:"lng"`       // 经度
	Code    string `json:"code"`      // 店铺码
	Phone   string `json:"phone"`     // 客服电话
	Wechat  string `json:"wechat"`    // 客服微信
	Logo    string `json:"logo"`      // 店招 logo
	Qr      string `json:"qr"`        // 店铺二维码
	Banner  []string `json:"banner"`  // 店招轮播广告图（最多10张）
	Open    bool   `json:"open"`      // 是否营业
	Notice  string `json:"notice"`    // 店铺公告

	AuditStatus int `json:"audit_status"` // 打印审核 1/0
	PickupStatus int `json:"pickup_status"` // 启用取件码 1/0（关闭=全局取消取件码）

	DocStatus  int        `json:"doc_status"`  // 文档打印开关 1/0
	DocPrinter string     `json:"doc_printer"` // 文档打印机
	DocPaper   []*DocPaper `json:"doc_paper"`  // 文档纸张计价表

	PhotoStatus  int          `json:"photo_status"`  // 照片打印开关 1/0
	PhotoPrinter string       `json:"photo_printer"` // 照片打印机
	PhotoPaper   []*PhotoPaper `json:"photo_paper"`  // 照片纸张计价表

	BlackSingleStatus int `json:"black_single_status"` // 黑白单面全局开关
	BlackDuplexStatus int `json:"black_duplex_status"` // 黑白双面全局开关
	ColorSingleStatus int `json:"color_single_status"` // 彩色单面全局开关
	ColorDuplexStatus int `json:"color_duplex_status"` // 彩色双面全局开关

	CreatedAt int64 `json:"created_at"` // 开通时间
}

// Machine 一机一码：一台打印设备绑定到一个店铺。
type Machine struct {
	ID      string `json:"id"`
	Name    string `json:"name"`     // 设备名/编号
	IP      string `json:"ip"`       // 设备 IP
	Code    string `json:"code"`     // 一机一码
	Enabled bool   `json:"enabled"`  // 是否启用
	Remark  string `json:"remark"`   // 备注
}

// CalcItems 返回计价项列表。
func (s *Store) CalcItems() ([]*CalculateItem, error) {
	var items []*CalculateItem
	if err := s.GetJSONSetting("calculate_items", &items); err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return items, nil
}

// SaveCalcItems 保存计价项列表。
func (s *Store) SaveCalcItems(items []*CalculateItem) error {
	return s.SetJSONSetting("calculate_items", items)
}

// ShopInfo 返回店铺信息。
func (s *Store) ShopInfo() (*ShopInfo, error) {
	info := &ShopInfo{}
	if err := s.GetJSONSetting("shop_info", info); err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return info, nil
}

// SaveShopInfo 保存店铺信息。
func (s *Store) SaveShopInfo(info *ShopInfo) error {
	return s.SetJSONSetting("shop_info", info)
}

// Machines 返回一机一码设备列表。
func (s *Store) Machines() ([]*Machine, error) {
	var list []*Machine
	if err := s.GetJSONSetting("machines", &list); err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return list, nil
}

// SaveMachines 保存一机一码设备列表。
func (s *Store) SaveMachines(list []*Machine) error {
	return s.SetJSONSetting("machines", list)
}

// PriceMachine 计价打印机器（拖文件到机器，按元/页自动计价）。
type PriceMachine struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`       // 机器名
	Price     float64 `json:"price"`      // 元/页
	Printer   string  `json:"printer"`    // 打印机
	PaperSize string  `json:"paper_size"` // 纸张
	Layout    int     `json:"layout"`     // 1=横版 0=竖版
	Color     int     `json:"color"`      // 1=彩色 0=黑白
	Duplex    int     `json:"duplex"`     // 1=双面 0=单面
}

// PriceRecord 计价打印记录。
type PriceRecord struct {
	ID         string  `json:"id"`
	Filename   string  `json:"filename"`
	FilePath   string  `json:"file_path"`
	PagesCount int     `json:"pages_count"` // 文档页数
	Pages      int     `json:"pages"`       // 计费页数
	Price      float64 `json:"price"`       // 元/页
	Amount     float64 `json:"amount"`      // 合计金额（元）
	Printer    string  `json:"printer"`
	PaperSize  string  `json:"paper_size"`
	Copies     int     `json:"copies"`
	Layout     int     `json:"layout"`
	Color      int     `json:"color"`
	Duplex     int     `json:"duplex"`
	CreatedAt  int64   `json:"created_at"`
}

// PriceMachines 返回计价打印机器列表。
func (s *Store) PriceMachines() ([]*PriceMachine, error) {
	var list []*PriceMachine
	if err := s.GetJSONSetting("price_machines", &list); err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return list, nil
}

// SavePriceMachines 保存计价打印机器列表。
func (s *Store) SavePriceMachines(list []*PriceMachine) error {
	return s.SetJSONSetting("price_machines", list)
}

// PriceRecords 返回计价打印记录。
func (s *Store) PriceRecords() ([]*PriceRecord, error) {
	var list []*PriceRecord
	if err := s.GetJSONSetting("price_records", &list); err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return list, nil
}

// SavePriceRecords 保存计价打印记录。
func (s *Store) SavePriceRecords(list []*PriceRecord) error {
	return s.SetJSONSetting("price_records", list)
}
