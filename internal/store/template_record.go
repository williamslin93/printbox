package store

import (
	"encoding/json"
	"time"
)

// TemplateRecord 模板的「打印数据」记录。
//
// 业务含义：一个模板 = 一套版式，一条记录 = 一次要打印的业务数据（如一张销售单）。
// 模板只描述「怎么排版」，记录描述「打什么内容」，两者分离后即可实现「批量打印」：
// 选多条记录 → 逐条套用模板 → 一次发送打印。
type TemplateRecord struct {
	ID         string         `json:"id"`
	TemplateID string         `json:"template_id"`
	Title      string         `json:"title"`      // 列表展示用标题，空则取第一条字段值
	Data       map[string]any `json:"data"`       // 字段 + rows 的原始数据
	Copies     int            `json:"copies"`     // 该条数据的默认打印份数（1~99）
	CreatedAt  int64          `json:"created_at"` // 秒
	UpdatedAt  int64          `json:"updated_at"` // 秒
}

const templateRecordCols = `id,template_id,title,data,copies,created_at,updated_at`

// ListTemplateRecords 按更新时间倒序列出某模板的记录（templateID 为空则列出全部）。
func (s *Store) ListTemplateRecords(templateID string) ([]*TemplateRecord, error) {
	q := `SELECT ` + templateRecordCols + ` FROM template_records`
	var args []any
	if templateID != "" {
		q += ` WHERE template_id=?`
		args = append(args, templateID)
	}
	q += ` ORDER BY updated_at DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*TemplateRecord
	for rows.Next() {
		r, err := scanTemplateRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetTemplateRecord 按 ID 取单条记录。
func (s *Store) GetTemplateRecord(id string) (*TemplateRecord, error) {
	row := s.db.QueryRow(`SELECT `+templateRecordCols+` FROM template_records WHERE id=?`, id)
	r, err := scanTemplateRecord(row)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// SaveTemplateRecord 新增或更新记录（按 ID 是否存在判断）。
func (s *Store) SaveTemplateRecord(r *TemplateRecord) error {
	now := time.Now().Unix()
	if r.CreatedAt == 0 {
		r.CreatedAt = now
	}
	r.UpdatedAt = now
	_, err := s.db.Exec(`INSERT INTO template_records (`+templateRecordCols+`)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET template_id=excluded.template_id,title=excluded.title,
			data=excluded.data,copies=excluded.copies,updated_at=excluded.updated_at`,
		r.ID, r.TemplateID, r.Title, jsonString(r.Data), r.Copies, r.CreatedAt, r.UpdatedAt)
	return err
}

// DeleteTemplateRecord 删除单条记录。
func (s *Store) DeleteTemplateRecord(id string) error {
	_, err := s.db.Exec(`DELETE FROM template_records WHERE id=?`, id)
	return err
}

// DeleteTemplateRecords 批量删除。
func (s *Store) DeleteTemplateRecords(ids []string) error {
	for _, id := range ids {
		if err := s.DeleteTemplateRecord(id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteTemplateRecordsByTemplate 删除某模板下的全部记录（删除模板时级联调用）。
func (s *Store) DeleteTemplateRecordsByTemplate(templateID string) error {
	_, err := s.db.Exec(`DELETE FROM template_records WHERE template_id=?`, templateID)
	return err
}

// CountTemplateRecords 统计某模板的记录数。
func (s *Store) CountTemplateRecords(templateID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM template_records WHERE template_id=?`, templateID).Scan(&n)
	return n, err
}

// scanTemplateRecord 扫描一行记录（*sql.Row 与 *sql.Rows 通用）。
func scanTemplateRecord(row interface{ Scan(...any) error }) (*TemplateRecord, error) {
	r := &TemplateRecord{}
	var raw string
	if err := row.Scan(&r.ID, &r.TemplateID, &r.Title, &raw, &r.Copies, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	if r.Copies <= 0 {
		r.Copies = 1
	}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &r.Data)
	}
	return r, nil
}

// jsonString 序列化为 JSON 文本（失败返回空对象，保证写入不为 NULL）。
func jsonString(v any) string {
	if v == nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
