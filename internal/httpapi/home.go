package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"daypost/internal/domain"
)

// ScoreFunc 是留给 agent 评审的接入点：给定用户与日期闭区间，返回每天的评审分数（0–100）。
// 现在没有实现；将来把函数赋给 Deps.Scores，热力图就会自动按分数分档，布局不用动。
type ScoreFunc func(ctx context.Context, userID int64, from, to string) (map[string]int, error)

// 热力等级（与 CSS 里的 --hm-0 … --hm-6 一一对应）：
//
//	0 未提交          灰
//	1 已提交，待评审   浅绿
//	2 评审 60–69      浅绿
//	3 评审 70–79      中绿
//	4 评审 80–89      深绿
//	5 评审 90–100     墨绿
//	6 评审 < 60       浅红
const (
	heatLevelNone      = 0
	heatLevelPending   = 1 // 已提交，还没有评分
	heatLevelScoreBase = 2 // 60–69
	heatLevelScoreMid  = 3 // 70–79
	heatLevelScoreHigh = 4 // 80–89
	heatLevelScoreTop  = 5 // 90–100
	heatLevelScoreLow  = 6 // < 60，浅红
)

// heatLevelForScore 把 0–100 的评审分数映射到热力等级。
func heatLevelForScore(score int) int {
	switch {
	case score >= 90:
		return heatLevelScoreTop
	case score >= 80:
		return heatLevelScoreHigh
	case score >= 70:
		return heatLevelScoreMid
	case score >= 60:
		return heatLevelScoreBase
	default:
		return heatLevelScoreLow
	}
}

// heatCell 是热力图的一格。
type heatCell struct {
	Date     string
	URL      string
	Level    int
	Status   string // 悬停提示的第二行：未提交 / 已提交 · 待评审 / 已提交 · 评分 92
	Fade     string // 超过半年的旧列，渐变淡出的样式类
	Empty    bool
	Selected bool
}

type homeData struct {
	baseData
	ShowStatusCard bool

	// 状态栏（热力图下方）
	SelectedLabel  string
	StatusPill     string
	StatusPillDone bool
	StatusText     string
	StatusNote     string
	ReportMeta     string
	ActionText     string
	ActionURL      string

	// 热力图
	HeatWeeks      int
	HeatTotal      int
	HeatCells      []heatCell
	HeatMonths     []string // 与列一一对应；空字符串表示这一列不标月份
	MonthSubmitted int
	MonthTotal     int

	// 教师/管理员首页：日报提交情况
	TeacherMode    bool
	BoardDate      string
	BoardDateLabel string
	CanCreateGroup bool

	// 教师首页：统计卡片 + 学生提交明细 + 月份选择
	TeacherStats   []statTile
	DetailRows     []studentRow
	ClassOptions   []classOption
	StudentTotal   int
	SubmittedTotal int
	MonthPickLabel string
	MonthOptions   []monthOption
}

// 热力图列数：填满卡片宽度并右侧留出一列空余。
// 26 周 = 半年；多出来的列（更早的日期）用 Fade 类渐变淡出。
const (
	heatWeeks     = 36 // 与 CSS 里的 repeat(36, 12px) 对应
	heatHalfWeeks = 26 // 「近半年」
)

var weekdayNames = [...]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}

func validDate(s string) bool {
	t, err := time.Parse(domain.DateLayout, s)
	return err == nil && t.Format(domain.DateLayout) == s
}

func (d Deps) handleHome(w http.ResponseWriter, r *http.Request, user *domain.User) {
	today := d.Reports.Today()
	loc := d.Reports.Location
	todayTime, err := time.ParseInLocation(domain.DateLayout, today, loc)
	if err != nil {
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}

	selected := r.URL.Query().Get("d")
	if !validDate(selected) {
		selected = ""
	}
	if selected == "" {
		selected = today
	}

	data := homeData{
		baseData: d.base(user, "首页", "home"),
	}

	if user.IsStudent() {
		data.ShowStatusCard = true
		submitted, err := d.fillHeatmap(r, &data, user, todayTime, selected)
		if err != nil {
			d.Logger.Error("组装热力图失败", "user_id", user.ID, "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
		if err := d.fillStatus(r, &data, user, today, selected, submitted); err != nil {
			d.Logger.Error("组装首页状态失败", "user_id", user.ID, "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
	} else if user.HasPermission(domain.PermReportViewGroup) {
		if err := d.fillTeacherBoard(r, &data, user, todayTime); err != nil {
			d.Logger.Error("组装教师首页失败", "user_id", user.ID, "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
	}

	d.renderPage(w, http.StatusOK, "home", data)
}

// fillHeatmap 生成最近 heatWeeks 周的提交热力图（周日为一周的第一天），
// 返回「已提交日期」集合供状态栏复用。
func (d Deps) fillHeatmap(r *http.Request, data *homeData, user *domain.User, todayTime time.Time, selected string) (map[string]bool, error) {
	today := todayTime.Format(domain.DateLayout)
	weekday := int(todayTime.Weekday()) // 周日 = 0
	weekStart := todayTime.AddDate(0, 0, -weekday)
	start := weekStart.AddDate(0, 0, -7*(heatWeeks-1))

	dates, err := d.Store.SubmittedDates(r.Context(), user.ID,
		start.Format(domain.DateLayout), today)
	if err != nil {
		return nil, err
	}
	submitted := map[string]bool{}
	for _, date := range dates {
		submitted[date] = true
	}

	// 可选：接入 agent 评审分数（现在为 nil）
	var scores map[string]int
	if d.Scores != nil {
		if got, err := d.Scores(r.Context(), user.ID, start.Format(domain.DateLayout), today); err != nil {
			d.Logger.Warn("读取评审分数失败", "user_id", user.ID, "error", err)
		} else {
			scores = got
		}
	}

	halfStart := start.AddDate(0, 0, (heatWeeks-heatHalfWeeks)*7)
	halfStartText := halfStart.Format(domain.DateLayout)

	cells := make([]heatCell, 0, heatWeeks*7)
	count := 0 // 只统计「近半年」内的提交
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
				Selected: ds == selected,
			}
			if submitted[ds] {
				cell.Level = heatLevelPending
				cell.Status = "已提交 · 待评审"
				if score, ok := scores[ds]; ok {
					cell.Level = heatLevelForScore(score)
					cell.Status = fmt.Sprintf("已提交 · 评分 %d", score)
				}
				if ds >= halfStartText {
					count++
				}
			}
			cells = append(cells, cell)
		}
	}

	// 月份标签
	months := buildMonthLabels(start, todayTime.Location())

	// 本月提交情况
	monthDays := time.Date(todayTime.Year(), todayTime.Month()+1, 0, 0, 0, 0, 0, todayTime.Location()).Day()
	monthSubmitted := 0
	for date := range submitted {
		if t, err := time.ParseInLocation(domain.DateLayout, date, todayTime.Location()); err == nil {
			if t.Year() == todayTime.Year() && t.Month() == todayTime.Month() {
				monthSubmitted++
			}
		}
	}

	data.HeatWeeks = heatWeeks
	data.HeatTotal = count
	data.HeatCells = cells
	data.HeatMonths = months
	data.MonthSubmitted = monthSubmitted
	data.MonthTotal = monthDays
	return submitted, nil
}

// buildMonthLabels 为热力图的列生成月份标签：只有当该月开头落在范围内
// （不是被左边界截断的月份）且块宽放得下标签时才标；还没过完的当月照常标。
func buildMonthLabels(start time.Time, loc *time.Location) []string {
	months := make([]string, heatWeeks)
	startDate := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	for w := 0; w < heatWeeks; {
		first := start.AddDate(0, 0, w*7)
		month := first.Month()
		end := w + 1
		for end < heatWeeks && start.AddDate(0, 0, end*7).Month() == month {
			end++
		}
		monthStart := time.Date(first.Year(), month, 1, 0, 0, 0, 0, loc)
		truncated := monthStart.Before(startDate)
		need := 2
		if month >= 10 {
			need = 3 // 「10 月」比「6 月」宽，多要一列
		}
		if !truncated && end-w >= need {
			months[w] = fmt.Sprintf("%d 月", int(month))
		}
		w = end
	}
	return months
}

// fadeClassForColumn 返回某一列（0 = 最早）的渐变淡出类名；
// 最近 heatHalfWeeks 列不淡出，更早的列越靠左越淡。
func fadeClassForColumn(column int) string {
	age := heatWeeks - 1 - column // 离今天有多少周
	beyond := age - (heatHalfWeeks - 1)
	if beyond <= 0 {
		return ""
	}
	if beyond > 10 {
		beyond = 10
	}
	return fmt.Sprintf("fade-%d", beyond)
}

// fillStatus 算出热力图下方状态栏的日期、状态标签、提示语与操作按钮。
func (d Deps) fillStatus(r *http.Request, data *homeData, user *domain.User, today, selected string, submitted map[string]bool) error {
	loc := d.Reports.Location
	st, _ := time.ParseInLocation(domain.DateLayout, selected, loc)
	data.SelectedLabel = fmt.Sprintf("%d 年 %d 月 %d 日 · %s", st.Year(), int(st.Month()), st.Day(), weekdayNames[st.Weekday()])

	if selected > today {
		data.StatusPill = "未到"
		data.StatusText = "这一天还未到"
		return nil
	}

	if submitted[selected] {
		data.StatusPill = "已提交"
		data.StatusPillDone = true
		if selected == today {
			data.StatusText = "你今日已提交报告"
		} else {
			data.StatusText = "这一天已提交报告"
		}
		if rep, err := d.Store.ReportByUserDate(r.Context(), user.ID, selected); err == nil && rep != nil {
			data.ReportMeta = fmt.Sprintf("第 %d 版 · %s 提交", rep.Version, rep.SubmittedAt.In(loc).Format("15:04"))
		}
		if user.CanSubmit() {
			data.ActionText = "修改报告"
			data.ActionURL = "/report/" + selected
		}
		return nil
	}

	data.StatusPill = "未提交"
	if selected == today {
		data.StatusText = "你今日还未提交报告"
		if user.CanSubmit() {
			data.ActionText = "去提交"
			data.ActionURL = "/report/" + selected
		}
		return nil
	}

	data.StatusText = "这一天还未有报告提交"
	if user.HasPermission(domain.PermReportBackfill) && d.Reports.BackfillAllowed(selected, today) {
		data.ActionText = "去补交"
		data.ActionURL = "/report/" + selected
	} else {
		data.StatusNote = "已超出可补交的期限"
	}
	return nil
}
