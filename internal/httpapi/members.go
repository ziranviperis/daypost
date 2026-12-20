package httpapi

import (
	"html/template"
	"net/http"
	"strconv"

	"daypost/internal/domain"
	"daypost/internal/webui"
)

type roleBadge struct {
	Name string
	Kind string // "" | "admin"
}

type memberUserRow struct {
	ID          int64
	Username    string
	DisplayName string
	Avatar      template.HTML
	Roles       []roleBadge
	GroupName   string
	Active      bool
	SuperAdmin  bool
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
	data := membersPageData{baseData: d.base(r, user, "成员管理", "")}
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
			SuperAdmin:  d.AdminUser != "" && u.Username == d.AdminUser,
		}
		// 身份可以叠加（例如学生 + 管理员）：按身份去重展示，管理员排最后
		seen := map[string]bool{}
		for _, role := range u.Roles {
			seen[role.Code] = true
		}
		codes := make([]string, 0, len(seen))
		for _, code := range []string{domain.RoleStudent, domain.RoleTeacher, domain.RoleAdmin} {
			if seen[code] {
				codes = append(codes, code)
				delete(seen, code)
			}
		}
		for _, role := range u.Roles {
			if seen[role.Code] {
				codes = append(codes, role.Code)
				delete(seen, role.Code)
			}
		}
		for _, code := range codes {
			name := roleNames[code]
			kind := ""
			if code == domain.RoleAdmin {
				kind = "admin"
				if row.SuperAdmin {
					name = "超级管理员"
				}
			}
			if name == "" {
				name = code
			}
			row.Roles = append(row.Roles, roleBadge{Name: name, Kind: kind})
			counts[code]++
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
