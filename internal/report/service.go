// Package report 实现报告提交的领域规则与 Markdown 存储。
//
// 本包不依赖 HTTP，也不含任何面向用户的文案：所有提示文字由接口层根据
// 领域错误码到 ui_strings 表里查，因此规则可以脱离协议单独测试。
package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strconv"
	"strings"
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

// Submit 提交（或重新提交）某用户某日的报告。
//
// 规则：
//   - 日期晚于今天 → REPORT_DATE_FUTURE
//   - 超出补交窗口 → REPORT_OUT_OF_WINDOW
//   - 往期提交记为补交；当日提交按截止时刻区分按时/迟交
//   - 同一人同一天只会有一条报告，重复提交使版本号自增并沉淀历史文件
func (s *Service) Submit(ctx context.Context, user *domain.User, date string, blocks map[string]string) (*View, error) {
	if err := validateDateShape(date); err != nil {
		return nil, err
	}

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

	version := 1
	if existing != nil {
		version = existing.Version + 1
	}

	meta := Meta{
		Date:        date,
		UserID:      user.ID,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Version:     version,
		FillType:    s.classify(date, today),
		SubmittedAt: s.Clock.Now().UTC(),
	}
	content := RenderMarkdown(meta, fields, cleaned)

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

	return &View{Date: date, Report: saved, Blocks: cleaned, Fields: fields}, nil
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
