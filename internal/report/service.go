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
		raw, err := s.Files.ReadFile(s.Files.Path(user.ID, date))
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
		raw, readErr := s.Files.ReadFile(s.Files.Path(user.ID, date))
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
	if existing != nil {
		version = existing.Version + 1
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

	if err := s.persist(user.ID, date, existing, content); err != nil {
		return nil, err
	}

	sum := sha256.Sum256(content)
	saved, err := s.Store.SubmitReport(ctx, store.SubmitParams{
		UserID:      user.ID,
		Date:        date,
		FillType:    meta.FillType,
		SHA256:      hex.EncodeToString(sum[:]),
		SubmittedAt: meta.SubmittedAt,
		EditorID:    user.ID,
		Source:      "web",
	})
	if err != nil {
		// 文件已写入但元数据未落库：保留文件不影响一致性（下次提交会重新覆盖），
		// 这里只把错误记录清楚，便于运维排查。
		s.logger().Error("写入报告元数据失败", "user_id", user.ID, "date", date, "error", err)
		return nil, err
	}

	// 把正文里引用的附件绑到这条报告上；不再引用的解绑，留给后台清理
	if err := s.Store.SetAttachmentReport(ctx, user.ID, saved.ID, collectAttachmentIDs(cleaned)); err != nil {
		s.logger().Warn("绑定报告附件失败", "user_id", user.ID, "date", date, "error", err)
	}

	// 提交成功后清掉草稿（一个用户只保留一份草稿）
	if err := s.ClearDraft(user.ID); err != nil {
		s.logger().Warn("清理草稿失败", "user_id", user.ID, "error", err)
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

// SaveDraft 保存用户的草稿：一个用户只保留一份，与日期无关。
// 草稿不校验必填，提交时再按字段规则校验。
func (s *Service) SaveDraft(ctx context.Context, user *domain.User, blocks map[string]string) error {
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

	meta := Meta{
		Date:        s.Today(),
		UserID:      user.ID,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Version:     0,
		FillType:    "draft",
		SubmittedAt: s.Clock.Now().UTC(),
	}
	content := RenderMarkdown(meta, fields, cleaned)
	if err := s.Files.WriteFile(s.Files.DraftPath(user.ID), content); err != nil {
		s.logger().Error("写入草稿失败", "user_id", user.ID, "error", err)
		return domain.NewError(domain.CodeInternal)
	}
	return nil
}

// LoadDraft 读取用户草稿；没有草稿时返回 (nil, false, nil)。
func (s *Service) LoadDraft(ctx context.Context, user *domain.User) (map[string]string, bool, error) {
	raw, err := s.Files.ReadFile(s.Files.DraftPath(user.ID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	doc, err := ParseMarkdown(raw)
	if err != nil {
		return nil, false, err
	}
	return doc.Blocks, true, nil
}

// ClearDraft 删除用户草稿；不存在时视为成功。
func (s *Service) ClearDraft(userID int64) error {
	err := os.Remove(s.Files.DraftPath(userID))
	if err != nil && !os.IsNotExist(err) {
		return err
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

// persist 把正文写入文件：先归档旧版本，再原子写入新版本。
func (s *Service) persist(userID int64, date string, existing *domain.Report, content []byte) error {
	mainPath := s.Files.Path(userID, date)

	if existing != nil {
		if err := s.Files.Archive(mainPath, s.Files.HistoryPath(userID, date, existing.Version)); err != nil {
			s.logger().Error("归档历史版本失败", "user_id", userID, "date", date, "error", err)
			return domain.NewError(domain.CodeInternal)
		}
	}

	if err := s.Files.WriteFile(mainPath, content); err != nil {
		s.logger().Error("写入报告正文失败", "user_id", userID, "date", date, "error", err)
		return domain.NewError(domain.CodeInternal)
	}
	return nil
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
