package report

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Files 负责报告正文的 Markdown 文件存储。
//
// 目录结构：
//
//	<data>/reports/<yyyy>/<mm>/<user_id>-<date>.md            当前版本
//	<data>/reports/<yyyy>/<mm>/history/<user_id>-<date>.v<n>.md  历史版本
//
// 选择文件而非数据库的原因：正文是长文本、以人读为主、需要能直接打开查看与备份，
// Markdown 天然满足；数据库只保存元数据与内容摘要，避免同一份正文两处存储产生分歧。
type Files struct {
	root      string
	draftRoot string
}

// NewFiles 创建报告与草稿目录并返回文件存储。
func NewFiles(dataDir string) (*Files, error) {
	root := filepath.Join(dataDir, "reports")
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, fmt.Errorf("创建报告目录失败: %w", err)
	}
	draftRoot := filepath.Join(dataDir, "drafts")
	if err := os.MkdirAll(draftRoot, 0o750); err != nil {
		return nil, fmt.Errorf("创建草稿目录失败: %w", err)
	}
	return &Files{root: root, draftRoot: draftRoot}, nil
}

// Root 返回报告根目录，供日志与运维脚本使用。
func (f *Files) Root() string { return f.root }

// DraftPath 返回某用户草稿文件的路径：一个用户只保留一份草稿。
func (f *Files) DraftPath(userID int64) string {
	return filepath.Join(f.draftRoot, fmt.Sprintf("%d.md", userID))
}

// Path 返回某用户某日报告的当前版本路径。date 必须是已校验的 YYYY-MM-DD。
func (f *Files) Path(userID int64, date string) string {
	return filepath.Join(f.root, date[0:4], date[5:7], fmt.Sprintf("%d-%s.md", userID, date))
}

// HistoryPath 返回某用户某日某历史版本的路径。
func (f *Files) HistoryPath(userID int64, date string, version int) string {
	return filepath.Join(f.root, date[0:4], date[5:7], "history", fmt.Sprintf("%d-%s.v%d.md", userID, date, version))
}

// ReadFile 读取文件内容。
func (f *Files) ReadFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取报告文件失败: %w", err)
	}
	return raw, nil
}

// WriteFile 原子写入文件：先写同目录临时文件，fsync 后 rename 覆盖。
func (f *Files) WriteFile(path string, content []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".daypost-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return fmt.Errorf("写入临时文件失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("同步临时文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时文件失败: %w", err)
	}
	if err := os.Chmod(tmpName, 0o640); err != nil {
		return fmt.Errorf("设置文件权限失败: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换报告文件失败: %w", err)
	}
	return nil
}

// RemoveUserFiles 删除某用户的草稿与指定日期的报告文件（含历史版本）；不存在视为成功。
func (f *Files) RemoveUserFiles(userID int64, dates []string) error {
	if err := os.Remove(f.DraftPath(userID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除草稿文件失败: %w", err)
	}
	for _, date := range dates {
		if len(date) < 10 {
			continue
		}
		current := f.Path(userID, date)
		if err := os.Remove(current); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除报告文件失败: %w", err)
		}
		pattern := filepath.Join(filepath.Dir(current), "history", fmt.Sprintf("%d-%s.v*.md", userID, date))
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return fmt.Errorf("查找历史报告文件失败: %w", err)
		}
		for _, path := range matches {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("删除历史报告文件失败: %w", err)
			}
		}
	}
	return nil
}

// Archive 把当前版本移动到历史目录；源文件不存在时视为成功。
func (f *Files) Archive(current, history string) error {
	if err := os.MkdirAll(filepath.Dir(history), 0o750); err != nil {
		return fmt.Errorf("创建历史目录失败: %w", err)
	}
	if err := os.Rename(current, history); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("归档历史版本失败: %w", err)
	}
	return nil
}
