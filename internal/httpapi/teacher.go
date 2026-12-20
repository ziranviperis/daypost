package httpapi

import (
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"daypost/internal/domain"
	"daypost/internal/report"
	"daypost/internal/store"
	"daypost/internal/webui"
)

// statTile 是教师首页/成员管理顶部的统计卡片。
type statTile struct {
	Icon  string // users | check | alert | clock
	Label string
	Value string
	Sub   string
	Kind  string // "" | "ok" | "warn"
}

// classOption 是「学生提交明细」里组别筛选的选项。
type classOption struct {
	ID   int64
	Name string
}

// monthOption 是页面右上角月份选择里的一个月。
type monthOption struct {
	Label  string
	URL    string
	Active bool
}

// studentRow 是「学生提交明细」里的一行。
type studentRow struct {
	UserID      int64
	Username    string
	DisplayName string
	Avatar      template.HTML
	GroupID     int64
	GroupName   string
	Submitted   bool
	SubmitTime  string
	ReviewState string
	ReportURL   string
}

// memberRow 是组里的一个成员（组管理页与组编辑页共用）。
type memberRow struct {
	UserID      int64
	Username    string
	DisplayName string
	Avatar      template.HTML
}

// heatLevelForRatio 把「提交人数 / 总人数」映射到热力等级：
// 0 人提交没有颜色，全员提交用最深一档。
func heatLevelForRatio(submitted, total int) int {
	if total <= 0 || submitted <= 0 {
		return heatLevelNone
	}
	if submitted >= total {
		return heatLevelScoreTop
	}
	ratio := float64(submitted) / float64(total)
	switch {
	case ratio >= 0.75:
		return heatLevelScoreHigh
	case ratio >= 0.5:
		return heatLevelScoreMid
	case ratio >= 0.25:
		return heatLevelScoreBase
	default:
		return 1
	}
}

// fillTeacherBoard 组装教师/管理员首页「日报提交情况」：
// 统计卡片 + 提交热力图（按提交比例分档）+ 学生提交明细（可按组筛选）。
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
	data.CanCreateGroup = user.HasPermission(domain.PermAdminUsers)

	groups, err := d.Store.GroupsForUser(r.Context(), user)
	if err != nil {
		return err
	}

	type studentInfo struct {
		user  domain.User
		group store.Group
	}
	seen := map[int64]bool{}
	var students []studentInfo
	data.ClassOptions = append(data.ClassOptions, classOption{ID: 0, Name: "全部组别"})
	for _, g := range groups {
		data.ClassOptions = append(data.ClassOptions, classOption{ID: g.ID, Name: g.Name})
		members, err := d.Store.GroupMembers(r.Context(), g.ID)
		if err != nil {
			return err
		}
		for _, m := range members {
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			students = append(students, studentInfo{user: m, group: g})
		}
	}

	ids := make([]int64, 0, len(students))
	for _, s := range students {
		ids = append(ids, s.user.ID)
	}
	submittedSet, err := d.Store.SubmittedUserIDs(r.Context(), date, ids)
	if err != nil {
		return err
	}

	data.StudentTotal = len(students)
	submittedCount := 0
	for _, s := range students {
		if submittedSet[s.user.ID] {
			submittedCount++
		}
	}
	data.SubmittedTotal = submittedCount

	for _, s := range students {
		row := studentRow{
			UserID:      s.user.ID,
			Username:    s.user.Username,
			DisplayName: s.user.DisplayName,
			Avatar:      webui.AvatarSVG(s.user.Username),
			GroupID:     s.group.ID,
			GroupName:   s.group.Name,
			Submitted:   submittedSet[s.user.ID],
			SubmitTime:  "—",
			ReviewState: "—",
		}
		if row.Submitted {
			row.ReviewState = "待评审"
			row.ReportURL = fmt.Sprintf("/reports/%d/%s", s.user.ID, date)
			if rep, err := d.Store.ReportByUserDate(r.Context(), s.user.ID, date); err == nil && rep != nil {
				row.SubmitTime = rep.SubmittedAt.In(loc).Format("01-02 15:04")
			}
		}
		data.DetailRows = append(data.DetailRows, row)
	}

	percent := func(n int) string {
		if data.StudentTotal == 0 {
			return "0%"
		}
		return fmt.Sprintf("%.1f%%", float64(n)/float64(data.StudentTotal)*100)
	}
	unsubmitted := data.StudentTotal - submittedCount
	data.TeacherStats = []statTile{
		{Icon: "users", Label: "学生总数", Value: strconv.Itoa(data.StudentTotal)},
		{Icon: "check", Label: "已提交", Value: strconv.Itoa(submittedCount), Sub: percent(submittedCount), Kind: "ok"},
		{Icon: "alert", Label: "未提交", Value: strconv.Itoa(unsubmitted), Sub: percent(unsubmitted), Kind: "warn"},
		{Icon: "clock", Label: "待评审", Value: strconv.Itoa(submittedCount)},
	}

	// 提交热力图：近 heatWeeks 周，颜色按「当天提交人数 / 学生总数」的比例
	weekday := int(todayTime.Weekday()) // 周日 = 0
	weekStart := todayTime.AddDate(0, 0, -weekday)
	start := weekStart.AddDate(0, 0, -7*(heatWeeks-1))

	counts, err := d.Store.SubmittedCountsByDate(r.Context(), start.Format(domain.DateLayout), today, ids)
	if err != nil {
		return err
	}

	cells := make([]heatCell, 0, heatWeeks*7)
	for w := 0; w < heatWeeks; w++ {
		fade := fadeClassForColumn(w)
		for wd := 0; wd < 7; wd++ {
			day := start.AddDate(0, 0, w*7+wd)
			ds := day.Format(domain.DateLayout)
			if ds > today {
				cells = append(cells, heatCell{Empty: true})
				continue
			}
			cell := heatCell{
				Date:     ds,
				URL:      "/?d=" + ds,
				Level:    heatLevelNone,
				Status:   "未提交",
				Fade:     fade,
				Selected: ds == date,
			}
			if data.StudentTotal > 0 {
				if n := counts[ds]; n > 0 {
					cell.Level = heatLevelForRatio(n, data.StudentTotal)
					cell.Status = fmt.Sprintf("已提交 %d / %d", n, data.StudentTotal)
				}
			}
			cells = append(cells, cell)
		}
	}
	data.HeatWeeks = heatWeeks
	data.HeatCells = cells
	data.HeatMonths = buildMonthLabels(start, loc)

	// 右上角月份选择：列出热力图覆盖到的月份（新的在前），选择一个月份跳到该月最后一天
	data.MonthPickLabel = fmt.Sprintf("%d 年 %d 月", dt.Year(), int(dt.Month()))
	var opts []monthOption
	cur := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, loc)
	lastMonth := time.Date(todayTime.Year(), todayTime.Month(), 1, 0, 0, 0, 0, loc)
	for !cur.After(lastMonth) {
		target := cur.AddDate(0, 1, -1)
		if target.After(todayTime) {
			target = todayTime
		}
		opts = append(opts, monthOption{
			Label:  fmt.Sprintf("%d 年 %d 月", cur.Year(), int(cur.Month())),
			URL:    "/?d=" + target.Format(domain.DateLayout),
			Active: cur.Year() == dt.Year() && cur.Month() == dt.Month(),
		})
		cur = cur.AddDate(0, 1, 0)
	}
	for i, j := 0, len(opts)-1; i < j; i, j = i+1, j-1 {
		opts[i], opts[j] = opts[j], opts[i]
	}
	data.MonthOptions = opts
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
