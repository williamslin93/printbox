package service

import (
	"os"
	"path/filepath"
	"sort"
	"time"
)

// StorageFile 单个存储文件信息。
type StorageFile struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	Path    string `json:"path"`
}

// StorageInfo 存储概览。
type StorageInfo struct {
	Dir        string         `json:"dir"`
	TotalSize  int64          `json:"total_size"` // 字节
	FileCount  int            `json:"file_count"`
	Files      []*StorageFile `json:"files"`
}

// GetStorageInfo 统计上传目录的占用与文件列表（含收款码子目录）。
func (s *Service) GetStorageInfo() (*StorageInfo, error) {
	dir := s.uploadDir()
	info := &StorageInfo{Dir: dir, Files: []*StorageFile{}}

	err := filepath.Walk(dir, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil // 跳过无法访问的文件
		}
		if fi.IsDir() {
			return nil
		}
		info.TotalSize += fi.Size()
		info.FileCount++
		rel, _ := filepath.Rel(dir, path)
		info.Files = append(info.Files, &StorageFile{
			Name:    rel,
			Size:    fi.Size(),
			ModTime: fi.ModTime().Unix(),
			Path:    path,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 按修改时间倒序
	sort.Slice(info.Files, func(i, j int) bool { return info.Files[i].ModTime > info.Files[j].ModTime })
	return info, nil
}

// CleanupStorage 清理上传目录中的文件。
// olderThan: 只清理早于该时长（分钟）的文件，<=0 表示清理全部。
// 返回删除的文件数与释放的字节数。
func (s *Service) CleanupStorage(olderThan int) (int, int64, error) {
	dir := s.uploadDir()
	cutoff := time.Now().Add(-time.Duration(olderThan) * time.Minute).Unix()
	var count int
	var freed int64

	if olderThan <= 0 {
		// 清空整个目录（重建）
		if err := os.RemoveAll(dir); err != nil {
			return 0, 0, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, 0, err
		}
		// 无法精确统计已删除字节数，返回已清空
		return -1, 0, nil
	}

	err := filepath.Walk(dir, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if fi.IsDir() {
			return nil
		}
		if fi.ModTime().Unix() < cutoff {
			if os.Remove(path) == nil {
				count++
				freed += fi.Size()
			}
		}
		return nil
	})
	return count, freed, err
}

// DeleteStorageFile 删除指定相对路径的文件（限制在上传目录内，防目录穿越）。
func (s *Service) DeleteStorageFile(rel string) error {
	dir := s.uploadDir()
	// 安全：拼接后校验仍在 dir 内
	full := filepath.Join(dir, rel)
	if !isSubPath(dir, full) {
		return os.ErrPermission
	}
	return os.Remove(full)
}

// isSubPath 判断 path 是否在 base 目录内（防目录穿越）。
func isSubPath(base, path string) bool {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return false
	}
	return rel != ".." && len(rel) > 0 && rel[0] != '.' && !filepath.IsAbs(rel)
}
