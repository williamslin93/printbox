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
CREATE INDEX IF NOT EXISTS idx_printers_enabled ON printers(enabled);`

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
	} {
		_, _ = db.Exec(`ALTER TABLE jobs ADD COLUMN ` + col)
	}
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

func (s *Store) CreateJob(j *Job) error {
	if j.CreatedAt == 0 {
		j.CreatedAt = time.Now().Unix()
	}
	_, err := s.db.Exec(`INSERT INTO jobs
		(id, code, filename, file_path, status, printer, copies, paper_size, amount, pay_status, pay_method, paid_amount, color, duplex, landscape, created_at, printed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.Code, j.Filename, j.FilePath, j.Status, j.Printer,
		j.Copies, j.PaperSize, j.Amount, j.PayStatus, j.PayMethod, j.PaidAmount,
		b2i(j.Color), b2i(j.Duplex), b2i(j.Landscape), j.CreatedAt, j.PrintedAt)
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) GetJob(id string) (*Job, error) {
	return scanJob(s.db.QueryRow(`SELECT id,code,filename,file_path,status,printer,copies,paper_size,amount,pay_status,pay_method,paid_amount,color,duplex,landscape,created_at,printed_at FROM jobs WHERE id=?`, id))
}

func (s *Store) GetJobByCode(code string) (*Job, error) {
	return scanJob(s.db.QueryRow(`SELECT id,code,filename,file_path,status,printer,copies,paper_size,amount,pay_status,pay_method,paid_amount,color,duplex,landscape,created_at,printed_at FROM jobs WHERE code=?`, code))
}

// ListJobs 按时间倒序列出任务。payStatus/status 均为可选过滤（空串表示不过滤）。
// status 可取 pending/printed/failed/rejected。
func (s *Store) ListJobs(payStatus, status string, limit int) ([]*Job, error) {
	q := `SELECT id,code,filename,file_path,status,printer,copies,paper_size,amount,pay_status,pay_method,paid_amount,color,duplex,landscape,created_at,printed_at FROM jobs`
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
		if err := rows.Scan(&j.ID, &j.Code, &j.Filename, &j.FilePath, &j.Status, &j.Printer, &j.Copies, &j.PaperSize, &j.Amount, &j.PayStatus, &j.PayMethod, &j.PaidAmount, &j.Color, &j.Duplex, &j.Landscape, &j.CreatedAt, &j.PrintedAt); err != nil {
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
	err := row.Scan(&j.ID, &j.Code, &j.Filename, &j.FilePath, &j.Status, &j.Printer, &j.Copies, &j.PaperSize, &j.Amount, &j.PayStatus, &j.PayMethod, &j.PaidAmount, &j.Color, &j.Duplex, &j.Landscape, &j.CreatedAt, &j.PrintedAt)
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
