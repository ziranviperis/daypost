// Package report 实现报告提交的领域规则与 Markdown 存储。
package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"daypost/internal/clock"
	"daypost/internal/domain"
	"daypost/internal/store"
)

// Service 编排「校验 → 渲染 → 落盘 → 写库」的提交流程。
type Service struct {
	Store        *store.Store
	Files        *Files
	Clock        clock.Clock
	Location     *time.Location
	Deadline     domain.Deadline
	BackfillDays int
	Logger       *slog.Logger

	// 同一个 (user, date) 的提交串行化，避免并发重提时版本号与文件互相打架。
	// 这是进程内锁：单实例部署足够，多实例部署需要换成数据库乐观锁。
	submitLocks sync.Map // key: "<user_id>:<date>" -> *sync.Mutex
}

// View 是接口层返回给前端的报告视图。
type View struct {
	Date   string
	Report *domain.Report
	Blocks map[string]string
	Fields []domain.Field
}

// Today 返回业务时区下的今天（YYYY-MM-DD）。
func (s *Service) Today() string {
	return s.Clock.Now().In(s.Location).Format(domain.DateLayout)
}

// Get 读取某用户某日的报告；不存在时返回空正文。
func (s *Service) Get(ctx context.Context, user *domain.User, date string) (*View, error) {
	if err := validateDateShape(date); err != nil {
		return nil, err
	}

	fields, err := s.Store.Fields(ctx)
	if err != nil {
		return nil, err
	}

	report, err := s.Store.ReportByUserDate(ctx, user.ID, date)
	if err != nil {
		return nil, err
	}

	blocks := make(map[string]string, len(fields))
	if report != nil {
		raw, err := s.Files.ReadVersion(user.ID, date, report.Version)
		if err != nil {
			s.logger().Error("读取报告正文失败", "user_id", user.ID, "date", date, "error", err)
			return nil, domain.NewError(domain.CodeInternal)
		}
		doc, err := ParseMarkdown(raw)
		if err != nil {
			s.logger().Error("解析报告正文失败", "user_id", user.ID, "date", date, "error", err)
			return nil, domain.NewError(domain.CodeInternal)
		}
		for _, field := range fields {
			if value, ok := doc.Blocks[field.Key]; ok {
				blocks[field.Key] = value
			}
		}
	}

	return &View{Date: date, Report: report, Blocks: blocks, Fields: fields}, nil
}

// SubmitLock 返回 (user, date) 对应的互斥锁。
func (s *Service) submitLock(userID int64, date string) *sync.Mutex {
	key := fmt.Sprintf("%d:%s", userID, date)
	mu, _ := s.submitLocks.LoadOrStore(key, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

// Submit 提交（或重新提交）某用户某日的报告。
//
// 规则：
//   - 日期晚于今天 → REPORT_DATE_FUTURE
//   - 超出补交窗口 → REPORT_OUT_OF_WINDOW
//   - 往期提交记为补交；当日提交按截止时刻区分按时/迟交
//   - 同一人同一天只会有一条报告，重复提交使版本号自增并沉淀历史文件
//   - 重新提交保留首次判定的 fill_type，以及已停用字段的旧正文
//
// 同一个 (user, date) 的提交在进程内串行执行，避免并发重提时版本号与文件互相覆盖。
func (s *Service) Submit(ctx context.Context, user *domain.User, date string, blocks map[string]string) (*View, error) {
	if err := validateDateShape(date); err != nil {
		return nil, err
	}

	mu := s.submitLock(user.ID, date)
	mu.Lock()
	defer mu.Unlock()

	today := s.Today()
	if date > today {
		return nil, domain.NewError(domain.CodeDateFuture)
	}
	if s.BackfillDays > 0 {
		if earliest := s.earliestDate(today); date < earliest {
			return nil, domain.NewError(domain.CodeOutOfWindow, "earliest_date", earliest)
		}
	}

	fields, err := s.Store.Fields(ctx)
	if err != nil {
		return nil, err
	}

	cleaned, err := validateBlocks(fields, blocks)
	if err != nil {
		return nil, err
	}

	existing, err := s.Store.ReportByUserDate(ctx, user.ID, date)
	if err != nil {
		return nil, err
	}

	// 旧文件：用来保留已停用字段的正文（字段停用不应让已提交的内容消失）
	var oldDoc *Document
	if existing != nil {
		raw, readErr := s.Files.ReadVersion(user.ID, date, existing.Version)
		if readErr != nil {
			s.logger().Warn("读取旧报告正文失败，停用字段内容可能无法保留", "user_id", user.ID, "date", date, "error", readErr)
		} else if doc, parseErr := ParseMarkdown(raw); parseErr == nil {
			oldDoc = doc
		}
	}

	active := make(map[string]bool, len(fields))
	for _, f := range fields {
		active[f.Key] = true
	}
	renderFields := append([]domain.Field(nil), fields...)
	if oldDoc != nil {
		for _, sec := range oldDoc.Sections {
			if active[sec.Key] {
				continue
			}
			if value, ok := oldDoc.Blocks[sec.Key]; ok && strings.TrimSpace(value) != "" {
				cleaned[sec.Key] = value
				label := sec.Label
				if label == "" {
					label = sec.Key
				}
				renderFields = append(renderFields, domain.Field{Key: sec.Key, Label: label})
			}
		}
	}

	version := 1
	expectedVersion := 0
	if existing != nil {
		version = existing.Version + 1
		expectedVersion = existing.Version
		// v0.1 的正文在 current 文件里；首次重提时先迁移成不可变版本文件。
		if err := s.Files.EnsureVersionFile(user.ID, date, existing.Version); err != nil {
			s.logger().Error("迁移旧版报告版本文件失败", "user_id", user.ID, "date", date, "error", err)
			return nil, domain.NewError(domain.CodeInternal)
		}
	}

	// fill_type 是首次判定的快照：之后改截止时刻配置、或重新提交，都不改写历史归类
	fillType := s.classify(date, today)
	if existing != nil && existing.FillType != "" {
		fillType = existing.FillType
	}

	meta := Meta{
		Date:        date,
		UserID:      user.ID,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Version:     version,
		FillType:    fillType,
		SubmittedAt: s.Clock.Now().UTC(),
	}
	content := RenderMarkdown(meta, renderFields, cleaned)

	// 先写不可变版本文件，再以数据库事务提交。写文件失败时旧版本完整；
	// 数据库提交失败时只会留下一个未被引用的新版本文件，不会破坏旧版本。
	if err := s.Files.WriteVersion(user.ID, date, version, content); err != nil {
		s.logger().Error("写入报告正文失败", "user_id", user.ID, "date", date, "error", err)
		return nil, domain.NewError(domain.CodeInternal)
	}

	sum := sha256.Sum256(content)
	saved, err := s.Store.SubmitReport(ctx, store.SubmitParams{
		UserID:          user.ID,
		Date:            date,
		FillType:        meta.FillType,
		SHA256:          hex.EncodeToString(sum[:]),
		SubmittedAt:     meta.SubmittedAt,
		EditorID:        user.ID,
		Source:          "web",
		ExpectedVersion: expectedVersion,
		AttachmentIDs:   collectAttachmentIDs(cleaned),
	})
	if err != nil {
		s.logger().Error("写入报告元数据失败", "user_id", user.ID, "date", date, "error", err)
		return nil, err
	}

	// 成功提交后移除 v0.1 旧版 current 文件；版本文件已经是唯一读取来源。
	if err := os.Remove(s.Files.Path(user.ID, date)); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.logger().Warn("清理旧版当前报告文件失败", "user_id", user.ID, "date", date, "error", err)
	}

	// 提交成功后清掉该日期的草稿及草稿附件保护记录。
	if err := s.ClearDraft(ctx, user.ID, date); err != nil {
		s.logger().Warn("清理草稿失败", "user_id", user.ID, "date", date, "error", err)
	}

	return &View{Date: date, Report: saved, Blocks: cleaned, Fields: fields}, nil
}

// attachmentRefRe 匹配正文里的站内附件地址，如 ![x](/a/12)。
var attachmentRefRe = regexp.MustCompile(`\(/a/(\d+)\)`)

// collectAttachmentIDs 从正文里收集被引用的附件 ID（去重）。
func collectAttachmentIDs(blocks map[string]string) []int64 {
	seen := map[int64]bool{}
	var ids []int64
	for _, text := range blocks {
		for _, m := range attachmentRefRe.FindAllStringSubmatch(text, -1) {
			id, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil || id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// Draft 是按用户 + 日期隔离的未提交草稿。
// Version 记录草稿基于的报告版本：0 表示该日期还没有正式报告；
// 已有报告时，只有基于当前版本的草稿才会被自动恢复，避免旧草稿覆盖新报告。
type Draft struct {
	Blocks  map[string]string
	Version int
}

// SaveDraft 保存某用户某日期的草稿。草稿不校验必填，提交时再按字段规则校验。
func (s *Service) SaveDraft(ctx context.Context, user *domain.User, date string, blocks map[string]string) error {
	if err := validateDateShape(date); err != nil {
		return err
	}
	if date > s.Today() {
		return domain.NewError(domain.CodeDateFuture)
	}
	fields, err := s.Store.Fields(ctx)
	if err != nil {
		return err
	}

	cleaned := make(map[string]string, len(fields))
	for _, f := range fields {
		value := strings.TrimSpace(blocks[f.Key])
		if f.MaxLength > 0 && utf8.RuneCountInString(value) > f.MaxLength {
			value = string([]rune(value)[:f.MaxLength])
		}
		cleaned[f.Key] = value
	}

	baseVersion := 0
	existing, err := s.Store.ReportByUserDate(ctx, user.ID, date)
	if err != nil {
		return err
	}
	if existing != nil {
		baseVersion = existing.Version
	}

	meta := Meta{
		Date:        date,
		UserID:      user.ID,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Version:     baseVersion,
		FillType:    "draft",
		SubmittedAt: s.Clock.Now().UTC(),
	}
	content := RenderMarkdown(meta, fields, cleaned)
	if err := s.Files.WriteFile(s.Files.DraftPathForDate(user.ID, date), content); err != nil {
		s.logger().Error("写入草稿失败", "user_id", user.ID, "date", date, "error", err)
		return domain.NewError(domain.CodeInternal)
	}
	if err := s.Store.SetDraftAttachments(ctx, user.ID, date, collectAttachmentIDs(cleaned)); err != nil {
		s.logger().Error("记录草稿附件失败", "user_id", user.ID, "date", date, "error", err)
		return domain.NewError(domain.CodeInternal)
	}
	return nil
}

// LoadDraft 读取某用户某日期的草稿；没有草稿时返回 (nil, false, nil)。
// v0.1 的旧草稿按元数据里的 report_date 归属，只在该日期匹配时迁移读取。
func (s *Service) LoadDraft(ctx context.Context, user *domain.User, date string) (*Draft, bool, error) {
	if err := validateDateShape(date); err != nil {
		return nil, false, err
	}
	path := s.Files.DraftPathForDate(user.ID, date)
	raw, err := s.Files.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, false, err
		}
		legacy := s.Files.DraftPath(user.ID)
		raw, err = s.Files.ReadFile(legacy)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, err
		}
		doc, parseErr := ParseMarkdown(raw)
		if parseErr != nil {
			return nil, false, parseErr
		}
		if doc.Meta["report_date"] != date {
			return nil, false, nil
		}
		if err := s.Files.WriteFile(path, raw); err == nil {
			_ = os.Remove(legacy)
		}
	}
	doc, err := ParseMarkdown(raw)
	if err != nil {
		return nil, false, err
	}
	version := 0
	if rawVersion := doc.Meta["version"]; rawVersion != "" {
		if parsed, parseErr := strconv.Atoi(rawVersion); parseErr == nil && parsed > 0 {
			version = parsed
		}
	}
	return &Draft{Blocks: doc.Blocks, Version: version}, true, nil
}

// ClearDraft 删除某用户某日期的草稿及草稿附件保护记录；不存在时视为成功。
func (s *Service) ClearDraft(ctx context.Context, userID int64, date string) error {
	var firstErr error
	if err := os.Remove(s.Files.DraftPathForDate(userID, date)); err != nil && !errors.Is(err, os.ErrNotExist) {
		firstErr = err
	}
	// v0.1 旧草稿只在该日期匹配时清理，避免误删其他日期。
	legacy := s.Files.DraftPath(userID)
	if raw, err := s.Files.ReadFile(legacy); err == nil {
		if doc, parseErr := ParseMarkdown(raw); parseErr == nil && doc.Meta["report_date"] == date {
			if err := os.Remove(legacy); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
				firstErr = err
			}
		}
	}
	if err := s.Store.DeleteDraftAttachments(ctx, userID, date); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// MigrateLegacyDrafts 在启动清理附件前把 v0.1 的按用户旧草稿迁移到
// 按用户 + 日期的路径，并登记其中的图片引用，避免启动时孤儿清理误删图片。
func (s *Service) MigrateLegacyDrafts(ctx context.Context) error {
	entries, err := os.ReadDir(s.Files.draftRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		userText := strings.TrimSuffix(entry.Name(), ".md")
		userID, err := strconv.ParseInt(userText, 10, 64)
		if err != nil || userID <= 0 {
			continue
		}
		legacyPath := filepath.Join(s.Files.draftRoot, entry.Name())
		raw, err := s.Files.ReadFile(legacyPath)
		if err != nil {
			s.logger().Warn("读取旧版草稿失败", "path", legacyPath, "error", err)
			continue
		}
		doc, err := ParseMarkdown(raw)
		if err != nil {
			s.logger().Warn("解析旧版草稿失败", "path", legacyPath, "error", err)
			continue
		}
		date := doc.Meta["report_date"]
		if validateDateShape(date) != nil {
			s.logger().Warn("旧版草稿缺少有效日期，保留原文件", "path", legacyPath)
			continue
		}
		target := s.Files.DraftPathForDate(userID, date)
		if _, err := os.Stat(target); err == nil {
			// 同日期已有新格式草稿，新格式优先，不覆盖。
			continue
		}
		if err := s.Files.WriteFile(target, raw); err != nil {
			s.logger().Warn("迁移旧版草稿失败", "path", legacyPath, "error", err)
			continue
		}
		if err := s.Store.SetDraftAttachments(ctx, userID, date, collectAttachmentIDs(doc.Blocks)); err != nil {
			s.logger().Warn("登记旧版草稿附件失败", "path", legacyPath, "error", err)
		}
		if err := os.Remove(legacyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.logger().Warn("删除旧版草稿失败", "path", legacyPath, "error", err)
		}
	}
	return nil
}

// classify 判定本次提交的填报类型。
func (s *Service) classify(date, today string) string {
	if date < today {
		return domain.FillBackfill
	}
	if s.Deadline.Enabled() {
		now := s.Clock.Now().In(s.Location)
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.Location)
		if now.After(s.Deadline.At(day)) {
			return domain.FillSameDayLate
		}
	}
	return domain.FillOnTime
}

// earliestDate 返回允许补交的最早日期。
func (s *Service) earliestDate(today string) string {
	start, err := time.ParseInLocation(domain.DateLayout, today, s.Location)
	if err != nil {
		return today
	}
	return start.AddDate(0, 0, -s.BackfillDays).Format(domain.DateLayout)
}

// EarliestDate 返回允许补交的最早日期（闭区间）。
func (s *Service) EarliestDate(today string) string { return s.earliestDate(today) }

// BackfillAllowed 判断某日期是否在允许提交的范围内（不晚于今天，且不早于补交窗口）。
func (s *Service) BackfillAllowed(date, today string) bool {
	if date > today {
		return false
	}
	if s.BackfillDays > 0 && date < s.earliestDate(today) {
		return false
	}
	return true
}

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// validateDateShape 校验日期字符串必须是严格的 YYYY-MM-DD。
func validateDateShape(date string) error {
	parsed, err := time.Parse(domain.DateLayout, date)
	if err != nil || parsed.Format(domain.DateLayout) != date {
		return domain.NewError(domain.CodeDateInvalid)
	}
	return nil
}

// validateBlocks 按字段定义校验正文：必填、长度上限，并剔除未定义的字段。
func validateBlocks(fields []domain.Field, input map[string]string) (map[string]string, error) {
	cleaned := make(map[string]string, len(fields))
	for _, field := range fields {
		value := strings.TrimSpace(input[field.Key])
		if field.Required && value == "" {
			return nil, domain.NewError(domain.CodeFieldRequired,
				"field", field.Key, "field_label", field.Label)
		}
		if field.MaxLength > 0 && utf8.RuneCountInString(value) > field.MaxLength {
			return nil, domain.NewError(domain.CodeFieldTooLong,
				"field", field.Key, "field_label", field.Label, "max", strconv.Itoa(field.MaxLength))
		}
		cleaned[field.Key] = value
	}
	return cleaned, nil
}
