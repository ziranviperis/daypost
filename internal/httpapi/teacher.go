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

// teacherDayCell 是教师首页左侧日历里的一天。
type teacherDayCell struct {
	Day      int
	URL      string
	Dot      string // "" 没人提交 | "all" 全员提交（绿）| "partial" 有学生未交（黄）
	Selected bool
	Today    bool
	Future   bool
	Empty    bool
}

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

func parseMonth(s string) (int, time.Month, bool) {
	t, err := time.Parse("2006-01", s)
	if err != nil {
		return 0, 0, false
	}
	return t.Year(), t.Month(), true
}

// fillTeacherBoard 组装教师/管理员首页：按组看某一天谁交了、谁没交。
// 选中日期默认今天，可以通过 ?d= 切换（不能超过今天）。
func (d Deps) fillTeacherBoard(r *http.Request, data *homeData, user *domain.User, todayTime time.Time) error {
	data.TeacherMode = true
	data.WrapClass = " wrap--board"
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
	allMembers := map[int64]bool{}
	for _, g := range groups {
		members, err := d.Store.GroupMembers(r.Context(), g.ID)
		if err != nil {
			return err
		}
		ids := make([]int64, 0, len(members))
		for _, m := range members {
			ids = append(ids, m.ID)
			allMembers[m.ID] = true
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

	// 左侧日历：显示哪个看 ?m=，默认显示选中日期所在月
	year, month := dt.Year(), dt.Month()
	if mParam := r.URL.Query().Get("m"); mParam != "" {
		if y, m, ok := parseMonth(mParam); ok {
			year, month = y, m
		}
	}
	first := time.Date(year, month, 1, 0, 0, 0, 0, loc)
	last := first.AddDate(0, 1, -1)

	allIDs := make([]int64, 0, len(allMembers))
	for id := range allMembers {
		allIDs = append(allIDs, id)
	}
	counts, err := d.Store.SubmittedCountsByDate(r.Context(),
		first.Format(domain.DateLayout), last.Format(domain.DateLayout), allIDs)
	if err != nil {
		return err
	}
	total := len(allIDs)

	monthParam := fmt.Sprintf("%04d-%02d", year, int(month))
	cells := make([]teacherDayCell, 0, 42)
	lead := (int(first.Weekday()) + 6) % 7 // 周一为一周第一天
	for i := 0; i < lead; i++ {
		cells = append(cells, teacherDayCell{Empty: true})
	}
	for day := 1; day <= last.Day(); day++ {
		cur := time.Date(year, month, day, 0, 0, 0, 0, loc)
		ds := cur.Format(domain.DateLayout)
		future := ds > today
		cell := teacherDayCell{
			Day:      day,
			Selected: ds == date,
			Today:    ds == today,
			Future:   future,
		}
		if !future {
			cell.URL = "/?m=" + monthParam + "&d=" + ds
			if total > 0 {
				switch submitted := counts[ds]; {
				case submitted <= 0:
					// 没人提交：不显示圆点
				case submitted >= total:
					cell.Dot = "all"
				default:
					cell.Dot = "partial"
				}
			}
		}
		cells = append(cells, cell)
	}
	for len(cells)%7 != 0 {
		cells = append(cells, teacherDayCell{Empty: true})
	}
	data.CalMonthTitle = fmt.Sprintf("%d 年 %d 月", year, int(month))
	data.CalPrevURL = "/?m=" + first.AddDate(0, -1, 0).Format("2006-01") + "&d=" + date
	data.CalNextURL = "/?m=" + first.AddDate(0, 1, 0).Format("2006-01") + "&d=" + date
	data.CalCells = cells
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
