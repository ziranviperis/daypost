package httpapi

import (
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"daypost/internal/domain"
	"daypost/internal/report"
	"daypost/internal/webui"
)

// memberRow 是组里的一个成员（组管理页与教师首页共用）。
type memberRow struct {
	UserID      int64
	Username    string
	DisplayName string
	Avatar      template.HTML
	Submitted   bool
	ReportURL   string
}

// groupBoard 是教师首页里一个组的提交情况。
type groupBoard struct {
	ID        int64
	Name      string
	Members   []memberRow
	Submitted int
	Total     int
}

// fillTeacherBoard 组装教师/管理员首页：按组看某一天谁交了、谁没交。
// 选中日期默认今天，可以通过 ?d= 切换（不能超过今天）。
func (d Deps) fillTeacherBoard(r *http.Request, data *homeData, user *domain.User, todayTime time.Time) error {
	data.TeacherMode = true
	loc := todayTime.Location()
	today := todayTime.Format(domain.DateLayout)

	date := r.URL.Query().Get("d")
	if !validDate(date) || date > today {
		date = today
	}
	dt, _ := time.ParseInLocation(domain.DateLayout, date, loc)

	data.BoardDate = date
	data.BoardDateLabel = fmt.Sprintf("%d 年 %d 月 %d 日 · %s", dt.Year(), int(dt.Month()), dt.Day(), weekdayNames[dt.Weekday()])
	data.BoardPrevURL = "/?d=" + dt.AddDate(0, 0, -1).Format(domain.DateLayout)
	if next := dt.AddDate(0, 0, 1); next.Format(domain.DateLayout) <= today {
		data.BoardNextURL = "/?d=" + next.Format(domain.DateLayout)
	}
	data.BoardTodayURL = "/?d=" + today
	data.CanCreateGroup = user.HasPermission(domain.PermAdminUsers)

	groups, err := d.Store.GroupsForUser(r.Context(), user)
	if err != nil {
		return err
	}
	for _, g := range groups {
		members, err := d.Store.GroupMembers(r.Context(), g.ID)
		if err != nil {
			return err
		}
		ids := make([]int64, 0, len(members))
		for _, m := range members {
			ids = append(ids, m.ID)
		}
		submitted, err := d.Store.SubmittedUserIDs(r.Context(), date, ids)
		if err != nil {
			return err
		}
		board := groupBoard{ID: g.ID, Name: g.Name, Total: len(members)}
		for _, m := range members {
			row := memberRow{
				UserID:      m.ID,
				Username:    m.Username,
				DisplayName: m.DisplayName,
				Avatar:      webui.AvatarSVG(m.Username),
				Submitted:   submitted[m.ID],
			}
			if row.Submitted {
				board.Submitted++
				row.ReportURL = fmt.Sprintf("/reports/%d/%s", m.ID, date)
			}
			board.Members = append(board.Members, row)
		}
		data.Groups = append(data.Groups, board)
	}
	return nil
}

// reportViewField 是只读报告视图里的一个字段。
type reportViewField struct {
	Label string
	HTML  template.HTML
}

type reportViewData struct {
	baseData
	TargetName string
	TargetUser string
	DateLabel  string
	HasReport  bool
	Fields     []reportViewField
	BackURL    string
}

// handleViewUserReport 让教师/管理员只读查看某个学生某天的报告。
func (d Deps) handleViewUserReport(w http.ResponseWriter, r *http.Request, user *domain.User) {
	targetID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	date := r.PathValue("date")
	if err != nil || targetID <= 0 || !validDate(date) {
		d.renderErrorPage(w, http.StatusNotFound, "页面不存在")
		return
	}
	today := d.Reports.Today()
	if date > today {
		d.renderErrorPage(w, http.StatusBadRequest, "不能查看未来日期的报告")
		return
	}

	target, err := d.Store.UserByID(r.Context(), targetID)
	if err != nil {
		d.Logger.Error("读取用户失败", "id", targetID, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if target == nil {
		d.renderErrorPage(w, http.StatusNotFound, "找不到该用户")
		return
	}
	if !d.canViewUserReport(user, target) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限查看该用户的报告")
		return
	}

	view, err := d.Reports.Get(r.Context(), target, date)
	if err != nil {
		d.Logger.Error("读取报告失败", "user_id", target.ID, "date", date, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}

	data := reportViewData{
		baseData:   d.base(user, "报告", ""),
		TargetName: target.DisplayName,
		TargetUser: target.Username,
		DateLabel:  dateLabel(date, d.Reports.Location),
		HasReport:  view.Report != nil,
		BackURL:    "/?d=" + date,
	}
	for _, f := range view.Fields {
		data.Fields = append(data.Fields, reportViewField{
			Label: f.Label,
			HTML:  template.HTML(report.RenderHTML(view.Blocks[f.Key])),
		})
	}
	d.renderPage(w, http.StatusOK, "reportview", data)
}

// canViewUserReport 判断当前用户是否可查看目标用户的报告。
func (d Deps) canViewUserReport(user, target *domain.User) bool {
	if user.ID == target.ID {
		return true
	}
	if user.HasPermission(domain.PermAdminUsers) {
		return true
	}
	if user.HasPermission(domain.PermReportViewGroup) && target.OrgUnitID != nil {
		return d.canManageGroup(user, *target.OrgUnitID)
	}
	return false
}

// canManageGroup 判断用户能否管理某个组：
// 管理员可以；teacher 角色是全局的可以；否则只能是该组的 teacher。
func (d Deps) canManageGroup(user *domain.User, groupID int64) bool {
	if user == nil {
		return false
	}
	if user.HasPermission(domain.PermAdminUsers) {
		return true
	}
	for _, r := range user.Roles {
		if r.Code != domain.RoleTeacher {
			continue
		}
		if r.GroupID == nil || *r.GroupID == groupID {
			return true
		}
	}
	return false
}
