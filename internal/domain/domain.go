// Package domain 定义跨层共享的领域类型与错误码。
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
	RoleStudent = "student"
	RoleTeacher = "teacher"
	RoleAdmin   = "admin"
)

// 权限码（与 permissions.code 对应）。
const (
	PermReportSubmit    = "report.submit"
	PermReportBackfill  = "report.submit.backfill"
	PermReportViewSelf  = "report.view.self"
	PermReportViewGroup = "report.view.group"
	PermAdminUsers      = "admin.users"
	PermAdminMeta       = "admin.meta"
	PermAuditView       = "audit.view"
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

// 错误码（机器可读，界面文案由 Go 侧给出）。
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
	CodeUploadTooLarge     = "UPLOAD_TOO_LARGE"
	CodeUploadInvalid      = "UPLOAD_INVALID"
)

// DateLayout 是系统内唯一的日期字符串格式。
const DateLayout = "2006-01-02"

// RoleAssignment 表示「某用户在某范围拥有某角色」。
// GroupID 为 nil 表示全局角色。
type RoleAssignment struct {
	Code    string
	GroupID *int64
}

// User 是登录态的用户投影，不含密码材料。
type User struct {
	ID                 int64
	Username           string
	DisplayName        string
	Status             string
	OrgUnitID          *int64
	MustChangePassword bool
	Roles              []RoleAssignment
	Permissions        []string
}

// IsActive 判断账号是否启用。
func (u *User) IsActive() bool { return u.Status == UserActive }

// HasRole 判断是否拥有某角色（任一范围）。
func (u *User) HasRole(code string) bool {
	for _, r := range u.Roles {
		if r.Code == code {
			return true
		}
	}
	return false
}

// HasPermission 判断是否拥有某权限。
func (u *User) HasPermission(code string) bool {
	for _, p := range u.Permissions {
		if p == code {
			return true
		}
	}
	return false
}

// IsStudent 判断是否学生身份（用于首页显示提交状态卡片）。
func (u *User) IsStudent() bool { return u.HasRole(RoleStudent) }

// CanSubmit 判断用户是否具备提交能力。
func (u *User) CanSubmit() bool {
	return u.IsActive() && u.HasPermission(PermReportSubmit)
}

// Field 是报告字段定义，全部来自 report_fields 表。
type Field struct {
	Key         string
	Label       string
	Placeholder string
	Hint        string
	Kind        string // text | markdown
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
