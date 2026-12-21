package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"daypost/internal/domain"
	"daypost/internal/store"
)

// AttachmentService 负责图片附件的校验、落盘与登记。
type AttachmentService struct {
	Store   *store.Store
	Root    string
	MaxSize int64
	// MaxUserBytes 限制单个用户全部附件记录的累计字节数，避免任意账号无限占盘。
	MaxUserBytes int64

	// Save 与清理共用一把锁：清理扫描磁盘时不能与“已写文件但尚未插入记录”
	// 的上传并发，否则刚上传的文件会被误判为孤儿。
	mu sync.Mutex
}

// NewAttachmentService 创建附件目录并返回服务。
func NewAttachmentService(st *store.Store, dataDir string) (*AttachmentService, error) {
	root := filepath.Join(dataDir, "uploads")
	if err := os.MkdirAll(filepath.Join(root, "img"), 0o750); err != nil {
		return nil, fmt.Errorf("创建附件目录失败: %w", err)
	}
	return &AttachmentService{
		Store:        st,
		Root:         root,
		MaxSize:      10 << 20,
		MaxUserBytes: 200 << 20,
	}, nil
}

// 只接受常见图片格式，按嗅探到的真实类型决定扩展名。
var allowedImages = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// Save 校验并保存一张图片，返回登记后的附件记录。
func (s *AttachmentService) Save(ctx context.Context, userID int64, filename string, data []byte) (*store.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(data) == 0 {
		return nil, domain.NewError(domain.CodeUploadInvalid)
	}
	if s.MaxSize > 0 && int64(len(data)) > s.MaxSize {
		return nil, domain.NewError(domain.CodeUploadTooLarge)
	}
	if s.MaxUserBytes > 0 {
		used, err := s.Store.AttachmentUsageForUser(ctx, userID)
		if err != nil {
			return nil, err
		}
		if used+int64(len(data)) > s.MaxUserBytes {
			return nil, domain.NewError(domain.CodeUploadTooLarge)
		}
	}

	mime := http.DetectContentType(data)
	ext, ok := allowedImages[mime]
	if !ok {
		return nil, domain.NewError(domain.CodeUploadInvalid)
	}

	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	target := filepath.Join(s.Root, "img", hexSum[:32]+ext)
	if _, err := os.Stat(target); err != nil {
		if err := os.WriteFile(target, data, 0o640); err != nil {
			return nil, fmt.Errorf("保存附件失败: %w", err)
		}
	}

	row := store.Attachment{
		UserID:      userID,
		Filename:    cleanFilename(filename),
		Mime:        mime,
		Size:        int64(len(data)),
		SHA256:      hexSum,
		StoragePath: target,
	}
	id, err := s.Store.CreateAttachment(ctx, row)
	if err != nil {
		return nil, err
	}
	row.ID = id
	return &row, nil
}

// Open 读取附件内容。
func (s *AttachmentService) Open(a *store.Attachment) ([]byte, error) {
	data, err := os.ReadFile(a.StoragePath)
	if err != nil {
		return nil, fmt.Errorf("读取附件失败: %w", err)
	}
	return data, nil
}

// CleanupOrphans 清理孤儿附件：未绑定报告且创建时间早于 before 的记录。
//
// 先在数据库里删行，再删除「没有任何记录引用」的磁盘文件——
// 文件按 sha 去重，多行可能指向同一个文件，所以不能按行直接删文件。
func (s *AttachmentService) CleanupOrphans(ctx context.Context, before time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	orphans, err := s.Store.ListOrphanAttachments(ctx, before)
	if err != nil {
		return 0, err
	}
	if len(orphans) == 0 {
		return 0, nil
	}

	deleted := 0
	for _, a := range orphans {
		if err := s.Store.DeleteAttachment(ctx, a.ID); err != nil {
			return deleted, err
		}
		deleted++
	}

	used, err := s.Store.AttachmentPaths(ctx)
	if err != nil {
		return deleted, err
	}
	dir := filepath.Join(s.Root, "img")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return deleted, nil
		}
		return deleted, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if used[path] {
			continue
		}
		// 没有数据库记录、但文件还很新：可能是上传正在进行或上次进程异常
		// 中断留下的文件，至少等过一个清理窗口再删除。
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(before) {
			continue
		}
		_ = os.Remove(path)
	}
	return deleted, nil
}

// Cleanup 清空所有上传文件（仅 debug 重置使用）。
func (s *AttachmentService) Cleanup() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(filepath.Join(s.Root, "img"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			_ = os.Remove(filepath.Join(s.Root, "img", entry.Name()))
		}
	}
	return nil
}

// cleanFilename 去掉路径成分并截断，中文名保留。
func cleanFilename(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if name == "." || name == "/" || name == "" {
		return "image"
	}
	runes := []rune(name)
	if len(runes) > 120 {
		name = string(runes[:120])
	}
	return name
}
