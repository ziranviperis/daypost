// Package domain 定义跨层共享的领域类型与错误码。
//
// 注意：本包不包含任何面向用户的文案。错误只携带机器可读的 code 与参数，
// 具体展示文字由 ui_strings 表提供，前端按 error.<code> 查找。
package domain

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 报告填报类型。
const (
	FillOnTime      = "on_time"       // 当日截止时间前提交
	FillSameDayLate = "same_day_late" // 当日提交但晚于截止时间
	FillBackfill    = "backfill"      // 往期补交
)

// 角色码（与 roles.code 对应）。
const (
	RoleAdmin  = "admin"
	RoleLeader = "leader"
	RoleMember = "member"
)

// 报告状态。
const (
	StatusSubmitted = "submitted"
)

// 用户状态。
const (
	UserActive   = "active"
	UserDisabled = "disabled"
)

// 错误码（机器可读，前端据此查 ui_strings）。
const (
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	CodeAccountDisabled    = "ACCOUNT_DISABLED"
	CodeUnauthorized       = "UNAUTHORIZED"
	CodeForbidden          = "FORBIDDEN"
	CodePayloadInvalid     = "PAYLOAD_INVALID"
	CodeCSRFFailed         = "CSRF_FAILED"
	CodeFieldRequired      = "FIELD_REQUIRED"
	CodeFieldTooLong       = "FIELD_TOO_LONG"
	CodeDateInvalid        = "REPORT_DATE_INVALID"
	CodeDateFuture         = "REPORT_DATE_FUTURE"
	CodeOutOfWindow        = "REPORT_OUT_OF_WINDOW"
	CodeNotFound           = "NOT_FOUND"
	CodeInternal           = "INTERNAL"
)

// DateLayout 是系统内唯一的日期字符串格式。
const DateLayout = "2006-01-02"

// User 是登录态的投影，不含密码材料。
type User struct {
	ID                 int64
	Username           string
	DisplayName        string
	Status             string
	RoleCode           string
	OrgUnitID          *int64
	GroupID            *int64 // v1 预留：所属组，恒为 nil
	MustChangePassword bool
}

// CanSubmit 判断用户是否具备提交能力。
func (u *User) CanSubmit() bool { return u.Status == UserActive }

// Role 是权限的集合。
type Role struct {
	Code        string
	Name        string
	Description string
}

// Field 是报告字段定义，全部来自 report_fields 表。
type Field struct {
	Key         string
	Label       string
	Placeholder string
	Required    bool
	MaxLength   int
	SortOrder   int
}

// Report 是报告的元数据投影。正文不在此结构内，而是以 Markdown 文件存储。
type Report struct {
	ID          int64
	UserID      int64
	Date        string
	FillType    string
	Version     int
	SubmittedAt time.Time
	SHA256      string
}

// Error 是带机器可读码的领域错误。
type Error struct {
	Code string
	Meta map[string]string
}

// Error 实现 error。
func (e *Error) Error() string { return e.Code }

// NewError 构造领域错误，kv 为成对的元数据键值。
func NewError(code string, kv ...string) *Error {
	meta := make(map[string]string, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		meta[kv[i]] = kv[i+1]
	}
	return &Error{Code: code, Meta: meta}
}

// AsError 从错误链中取出领域错误。
func AsError(err error) (*Error, bool) {
	var target *Error
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// Deadline 表示当日按时提交的截止时刻；零值表示当日不设截止时刻（24:00）。
type Deadline struct {
	enabled bool
	hour    int
	minute  int
}

// ParseDeadline 解析 "HH:MM" 形式的截止时刻；"24:00" 或空串表示不设截止。
func ParseDeadline(spec string) (Deadline, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" || trimmed == "24:00" || trimmed == "24:00:00" {
		return Deadline{}, nil
	}
	parts := strings.Split(trimmed, ":")
	if len(parts) < 2 {
		return Deadline{}, fmt.Errorf("截止时刻需要 HH:MM 格式，收到 %q", spec)
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 24 {
		return Deadline{}, fmt.Errorf("截止时刻的小时部分非法: %q", spec)
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return Deadline{}, fmt.Errorf("截止时刻的分钟部分非法: %q", spec)
	}
	if hour == 24 {
		return Deadline{}, nil
	}
	return Deadline{enabled: true, hour: hour, minute: minute}, nil
}

// Enabled 表示是否配置了当日截止时刻。
func (d Deadline) Enabled() bool { return d.enabled }

// At 返回 day 当天的截止时刻。
func (d Deadline) At(day time.Time) time.Time {
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	return start.Add(time.Duration(d.hour)*time.Hour + time.Duration(d.minute)*time.Minute)
}
