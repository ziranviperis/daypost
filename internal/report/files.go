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
//	<data>/reports/<yyyy>/<mm>/history/<user_id>-<date>.v<n>.md  每个正式版本（不可变）
//	<data>/reports/<yyyy>/<mm>/<user_id>-<date>.md                v0.1 旧版当前文件（只读兼容）
//	<data>/drafts/<user_id>/<date>.md                            按日期隔离的草稿
//	<data>/drafts/<user_id>.md                                   v0.1 旧版草稿（只读兼容）
//
// 新版本一律写入不可变的版本文件，数据库中的 version 是唯一提交点：文件写入失败时
// 旧版本仍然完整，数据库写入失败时只会留下一个未被引用的新版本文件。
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

// DraftPath 返回 v0.1 旧版草稿路径，仅用于读取兼容。
func (f *Files) DraftPath(userID int64) string {
	return filepath.Join(f.draftRoot, fmt.Sprintf("%d.md", userID))
}

// DraftPathForDate 返回某用户某日草稿的路径。
func (f *Files) DraftPathForDate(userID int64, date string) string {
	return filepath.Join(f.draftRoot, fmt.Sprintf("%d", userID), date+".md")
}

// Path 返回 v0.1 旧版当前报告文件路径，仅用于升级兼容。date 必须是已校验的 YYYY-MM-DD。
func (f *Files) Path(userID int64, date string) string {
	return filepath.Join(f.root, date[0:4], date[5:7], fmt.Sprintf("%d-%s.md", userID, date))
}

// VersionPath 返回某用户某日某正式版本的不可变文件路径。
func (f *Files) VersionPath(userID int64, date string, version int) string {
	return filepath.Join(f.root, date[0:4], date[5:7], "history", fmt.Sprintf("%d-%s.v%d.md", userID, date, version))
}

// HistoryPath 与 VersionPath 相同，保留旧调用点语义。
func (f *Files) HistoryPath(userID int64, date string, version int) string {
	return f.VersionPath(userID, date, version)
}

// ReadVersion 读取指定版本；v0.1 数据库只有旧版 current 文件时回退读取它。
func (f *Files) ReadVersion(userID int64, date string, version int) ([]byte, error) {
	raw, err := f.ReadFile(f.VersionPath(userID, date, version))
	if err == nil {
		return raw, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return f.ReadFile(f.Path(userID, date))
}

// EnsureVersionFile 确保升级前数据库的当前版本有对应的不可变文件。
// 若版本文件不存在而旧版 current 文件存在，会把它移动到版本路径；
// 该操作在数据库提交前完成，即使后续失败，旧版本也仍可按数据库版本读取。
func (f *Files) EnsureVersionFile(userID int64, date string, version int) error {
	versionPath := f.VersionPath(userID, date, version)
	if _, err := os.Stat(versionPath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查报告版本文件失败: %w", err)
	}
	legacy := f.Path(userID, date)
	if _, err := os.Stat(legacy); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("报告版本文件缺失: %w", err)
		}
		return fmt.Errorf("检查旧版报告文件失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(versionPath), 0o750); err != nil {
		return fmt.Errorf("创建历史目录失败: %w", err)
	}
	if err := os.Rename(legacy, versionPath); err != nil {
		return fmt.Errorf("迁移旧版报告文件失败: %w", err)
	}
	return nil
}

// WriteVersion 原子写入一个新的不可变版本文件。
func (f *Files) WriteVersion(userID int64, date string, version int, content []byte) error {
	return f.WriteFile(f.VersionPath(userID, date, version), content)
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
		return fmt.Errorf("删除旧版草稿文件失败: %w", err)
	}
	if err := os.RemoveAll(filepath.Join(f.draftRoot, fmt.Sprintf("%d", userID))); err != nil {
		return fmt.Errorf("删除草稿目录失败: %w", err)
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
