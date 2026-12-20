package httpapi

import (
	"html/template"
	"net/http"
	"strconv"

	"daypost/internal/domain"
	"daypost/internal/webui"
)

type memberUserRow struct {
	ID          int64
	Username    string
	DisplayName string
	Avatar      template.HTML
	Roles       []string
	GroupName   string
	Active      bool
}

type membersPageData struct {
	baseData
	Rows         []memberUserRow
	Stats        []statTile
	GroupOptions []classOption
}

// handleMembersPage 渲染「成员管理」页（前端先行：新增/编辑/删除暂不提交）。
func (d Deps) handleMembersPage(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !user.HasPermission(domain.PermAdminUsers) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限访问成员管理")
		return
	}

	users, err := d.Store.ListUsers(r.Context())
	if err != nil {
		d.Logger.Error("读取用户列表失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	groups, err := d.Store.ListGroups(r.Context())
	if err != nil {
		d.Logger.Error("读取组列表失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	roleNames, err := d.Store.RoleNames(r.Context())
	if err != nil {
		d.Logger.Error("读取角色名失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}

	groupName := make(map[int64]string, len(groups))
	data := membersPageData{baseData: d.base(user, "成员管理", "")}
	for _, g := range groups {
		groupName[g.ID] = g.Name
		data.GroupOptions = append(data.GroupOptions, classOption{ID: g.ID, Name: g.Name})
	}

	counts := map[string]int{}
	for _, u := range users {
		row := memberUserRow{
			ID:          u.ID,
			Username:    u.Username,
			DisplayName: u.DisplayName,
			Avatar:      webui.AvatarSVG(u.Username),
			Active:      u.Status == domain.UserActive,
		}
		for _, role := range u.Roles {
			name := roleNames[role.Code]
			if name == "" {
				name = role.Code
			}
			row.Roles = append(row.Roles, name)
			counts[role.Code]++
		}
		if u.OrgUnitID != nil {
			row.GroupName = groupName[*u.OrgUnitID]
		}
		data.Rows = append(data.Rows, row)
	}

	data.Stats = []statTile{
		{Icon: "users", Label: "用户总数", Value: strconv.Itoa(len(users))},
		{Icon: "check", Label: "学生", Value: strconv.Itoa(counts[domain.RoleStudent]), Kind: "ok"},
		{Icon: "users", Label: "教师", Value: strconv.Itoa(counts[domain.RoleTeacher])},
		{Icon: "alert", Label: "管理员", Value: strconv.Itoa(counts[domain.RoleAdmin]), Kind: "warn"},
	}
	d.renderPage(w, http.StatusOK, "members", data)
}
