package httpapi

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"daypost/internal/domain"
	"daypost/internal/webui"
)

// groupListItem 是组管理页左侧的分组列表项。
type groupListItem struct {
	ID          int64
	Name        string
	MemberCount int
	Active      bool
	URL         string
}

// groupDetailView 是组管理页右侧当前选中的组。
type groupDetailView struct {
	ID       int64
	Name     string
	Members  []memberRow
	Teachers []memberRow
	EditURL  string
}

type groupPageData struct {
	baseData
	Groups    []groupListItem
	Detail    *groupDetailView
	Edit      *groupEditData
	CanCreate bool
	Error     string
}

// groupEditData 是「编辑分组」弹窗/页面所需的数据。
type groupEditData struct {
	baseData
	GroupID           int64
	GroupName         string
	Members           []memberRow
	Teachers          []memberRow
	AvailableMembers  []memberRow
	AvailableTeachers []memberRow
	CanAssignTeacher  bool
	Modal             bool
	BackURL           string
}

func (d Deps) buildGroupsData(r *http.Request, user *domain.User) ([]groupListItem, *groupDetailView, *groupEditData, error) {
	groups, err := d.Store.GroupsForUser(r.Context(), user)
	if err != nil {
		return nil, nil, nil, err
	}

	selectedID, _ := strconv.ParseInt(r.URL.Query().Get("g"), 10, 64)
	exists := false
	for _, g := range groups {
		if g.ID == selectedID {
			exists = true
			break
		}
	}
	if !exists && len(groups) > 0 {
		selectedID = groups[0].ID
	}

	items := make([]groupListItem, 0, len(groups))
	var detail *groupDetailView
	var edit *groupEditData
	for _, g := range groups {
		members, err := d.Store.GroupMembers(r.Context(), g.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		items = append(items, groupListItem{
			ID:          g.ID,
			Name:        g.Name,
			MemberCount: len(members),
			Active:      g.ID == selectedID,
			URL:         "/groups?g=" + strconv.FormatInt(g.ID, 10),
		})
		if g.ID == selectedID {
			dv := &groupDetailView{
				ID:      g.ID,
				Name:    g.Name,
				EditURL: "/groups/" + strconv.FormatInt(g.ID, 10) + "/edit",
			}
			for _, m := range members {
				dv.Members = append(dv.Members, memberRow{
					UserID: m.ID, Username: m.Username, DisplayName: m.DisplayName,
					Avatar: webui.AvatarSVG(m.Username),
				})
			}
			edit, err = d.loadGroupEditData(r.Context(), user, g.ID, g.Name)
			if err != nil {
				return nil, nil, nil, err
			}
			edit.Modal = true
			dv.Teachers = edit.Teachers
			detail = dv
		}
	}
	return items, detail, edit, nil
}

func (d Deps) renderGroups(w http.ResponseWriter, r *http.Request, user *domain.User, errMsg string, status int) {
	items, detail, edit, err := d.buildGroupsData(r, user)
	if err != nil {
		d.Logger.Error("读取组数据失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	base := d.base(r, user, "组管理", "groups")
	base.WrapClass = " wrap--groups"
	data := groupPageData{
		baseData:  base,
		Groups:    items,
		Detail:    detail,
		Edit:      edit,
		CanCreate: user.HasPermission(domain.PermAdminUsers),
		Error:     errMsg,
	}
	d.renderPage(w, status, "groups", data)
}

func (d Deps) handleGroupsPage(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !user.HasPermission(domain.PermReportViewGroup) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限访问组管理")
		return
	}
	d.renderGroups(w, r, user, "", http.StatusOK)
}

// loadGroupEditData 读取编辑分组所需的数据（组管理弹窗与独立页面共用）。
func (d Deps) loadGroupEditData(ctx context.Context, user *domain.User, groupID int64, groupName string) (*groupEditData, error) {
	members, err := d.Store.GroupMembers(ctx, groupID)
	if err != nil {
		return nil, err
	}
	teachers, err := d.Store.GroupTeachers(ctx, groupID)
	if err != nil {
		return nil, err
	}
	users, err := d.Store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := d.Store.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	groupNames := make(map[int64]string, len(groups))
	activeGroups := make(map[int64]bool, len(groups))
	for _, g := range groups {
		groupNames[g.ID] = g.Name
		activeGroups[g.ID] = true
	}
	canTransfer := user.HasPermission(domain.PermAdminUsers)

	data := &groupEditData{
		GroupID:          groupID,
		GroupName:        groupName,
		CanAssignTeacher: user.HasPermission(domain.PermAdminUsers),
		BackURL:          "/groups?g=" + strconv.FormatInt(groupID, 10),
	}
	memberIDs := make(map[int64]bool, len(members))
	for _, m := range members {
		memberIDs[m.ID] = true
		data.Members = append(data.Members, memberRow{
			UserID: m.ID, Username: m.Username, DisplayName: m.DisplayName,
			Avatar: webui.AvatarSVG(m.Username),
		})
	}
	teacherIDs := make(map[int64]bool, len(teachers))
	for _, t := range teachers {
		teacherIDs[t.ID] = true
		data.Teachers = append(data.Teachers, memberRow{
			UserID: t.ID, Username: t.Username, DisplayName: t.DisplayName,
			Avatar: webui.AvatarSVG(t.Username),
		})
	}

	for _, u := range users {
		if u.Status != domain.UserActive {
			continue
		}
		if u.HasRole(domain.RoleStudent) && !memberIDs[u.ID] {
			groupName := ""
			if u.OrgUnitID != nil {
				groupName = groupNames[*u.OrgUnitID]
			}
			// 非管理员教师只能把尚未归组的学生加入自己的组，不能把其他组的
			// 学生直接“拉”过来；管理员可以调整任意学生的组归属。
			if !canTransfer && u.OrgUnitID != nil && activeGroups[*u.OrgUnitID] {
				continue
			}
			data.AvailableMembers = append(data.AvailableMembers, memberRow{
				UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
				Avatar: webui.AvatarSVG(u.Username), GroupName: groupName,
			})
		}
		if u.HasRole(domain.RoleTeacher) && !teacherIDs[u.ID] {
			globalTeacher := false
			alreadyInGroup := false
			for _, role := range u.Roles {
				if role.Code != domain.RoleTeacher {
					continue
				}
				if role.GroupID == nil {
					globalTeacher = true
				} else if *role.GroupID == groupID {
					alreadyInGroup = true
				}
			}
			if !globalTeacher && !alreadyInGroup {
				data.AvailableTeachers = append(data.AvailableTeachers, memberRow{
					UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
					Avatar: webui.AvatarSVG(u.Username),
				})
			}
		}
	}
	sort.Slice(data.AvailableMembers, func(i, j int) bool {
		return data.AvailableMembers[i].Username < data.AvailableMembers[j].Username
	})
	sort.Slice(data.AvailableTeachers, func(i, j int) bool {
		return data.AvailableTeachers[i].Username < data.AvailableTeachers[j].Username
	})
	return data, nil
}

// handleGroupEditPage 渲染「编辑分组」独立页（组管理弹窗的直达兜底；前端先行，表单暂不提交）。
func (d Deps) handleGroupEditPage(w http.ResponseWriter, r *http.Request, user *domain.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	group, err := d.Store.GroupByID(r.Context(), id)
	if err != nil {
		d.Logger.Error("读取组失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if group == nil {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	if !d.canManageGroup(user, id) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限管理这个组")
		return
	}

	edit, err := d.loadGroupEditData(r.Context(), user, group.ID, group.Name)
	if err != nil {
		d.Logger.Error("读取组编辑数据失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	edit.baseData = d.base(r, user, "编辑分组", "groups")
	d.renderPage(w, http.StatusOK, "groupedit", edit)
}

// handleGroupRename 修改组名（有组管理权限的用户可操作自己管理的组）。
func (d Deps) handleGroupRename(w http.ResponseWriter, r *http.Request, user *domain.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	group, err := d.Store.GroupByID(r.Context(), id)
	if err != nil {
		d.Logger.Error("读取组失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if group == nil {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	if !d.canManageGroup(user, id) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限管理这个组")
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || len([]rune(name)) > 50 {
		d.renderGroups(w, r, user, "组名不能为空且不超过 50 个字符", http.StatusBadRequest)
		return
	}
	if err := d.Store.RenameGroup(r.Context(), id, name); err != nil {
		d.Logger.Warn("重命名组失败", "group_id", id, "error", err)
		d.renderGroups(w, r, user, "保存失败（组名可能已存在）", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/groups?g="+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// handleGroupDelete 删除组（仅管理员）。
func (d Deps) handleGroupDelete(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !user.HasPermission(domain.PermAdminUsers) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限删除组")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	group, err := d.Store.GroupByID(r.Context(), id)
	if err != nil {
		d.Logger.Error("读取组失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if group == nil {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	if err := d.Store.DeleteGroup(r.Context(), id); err != nil {
		d.Logger.Error("删除组失败", "group_id", id, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	d.audit(r, user.ID, "admin.group.delete", "group", group.Name)
	http.Redirect(w, r, "/groups", http.StatusSeeOther)
}

func (d Deps) handleGroupCreate(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !user.HasPermission(domain.PermAdminUsers) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限创建组")
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		d.renderGroups(w, r, user, "组名不能为空", http.StatusBadRequest)
		return
	}
	rootID, err := d.Store.RootOrgUnitID(r.Context())
	if err != nil {
		d.Logger.Error("读取组织失败", "error", err)
		d.renderGroups(w, r, user, "读取组织失败", http.StatusInternalServerError)
		return
	}
	if _, err := d.Store.CreateGroup(r.Context(), rootID, name); err != nil {
		d.Logger.Warn("创建组失败", "name", name, "error", err)
		d.renderGroups(w, r, user, "创建失败（组名可能已存在）", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/groups", http.StatusSeeOther)
}

func (d Deps) handleGroupAddMember(w http.ResponseWriter, r *http.Request, user *domain.User) {
	groupID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || groupID <= 0 {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	group, err := d.Store.GroupByID(r.Context(), groupID)
	if err != nil {
		d.Logger.Error("读取组失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if group == nil {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	if !d.canManageGroup(user, groupID) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限管理这个组")
		return
	}

	if err := r.ParseForm(); err != nil {
		d.renderGroups(w, r, user, "请求内容格式不正确", http.StatusBadRequest)
		return
	}
	seen := map[string]bool{}
	var usernames []string
	for _, raw := range r.PostForm["username"] {
		name := strings.TrimSpace(raw)
		if name != "" && !seen[name] {
			seen[name] = true
			usernames = append(usernames, name)
		}
	}
	if len(usernames) == 0 {
		d.renderGroups(w, r, user, "请选择要添加的用户", http.StatusBadRequest)
		return
	}
	targets := make([]*domain.User, 0, len(usernames))
	for _, username := range usernames {
		target, err := d.Store.FindUserByUsername(r.Context(), username)
		if err != nil {
			d.Logger.Error("读取用户失败", "username", username, "error", err)
			d.renderGroups(w, r, user, "读取账号失败", http.StatusInternalServerError)
			return
		}
		if target == nil {
			d.renderGroups(w, r, user, "找不到账号「"+username+"」", http.StatusBadRequest)
			return
		}
		targets = append(targets, target)
	}
	for _, target := range targets {
		if target.Status != domain.UserActive || !target.HasRole(domain.RoleStudent) {
			d.renderGroups(w, r, user, "只能把启用中的学生加入组", http.StatusBadRequest)
			return
		}
		if !user.HasPermission(domain.PermAdminUsers) && target.OrgUnitID != nil {
			currentGroup, err := d.Store.GroupByID(r.Context(), *target.OrgUnitID)
			if err != nil {
				d.Logger.Error("读取学生当前组失败", "user_id", target.ID, "error", err)
				d.renderGroups(w, r, user, "读取学生所属组失败", http.StatusInternalServerError)
				return
			}
			if currentGroup != nil && currentGroup.ID != groupID {
				d.renderGroups(w, r, user, "该学生已在其他组，请联系管理员调整", http.StatusBadRequest)
				return
			}
		}
		if err := d.Store.AddGroupMember(r.Context(), groupID, target.ID); err != nil {
			d.Logger.Error("添加组成员失败", "error", err)
			d.renderGroups(w, r, user, "添加成员失败", http.StatusInternalServerError)
			return
		}
	}
	http.Redirect(w, r, "/groups?g="+strconv.FormatInt(groupID, 10), http.StatusSeeOther)
}

func (d Deps) handleGroupRemoveMember(w http.ResponseWriter, r *http.Request, user *domain.User) {
	groupID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	uid, err2 := strconv.ParseInt(r.PathValue("uid"), 10, 64)
	if err != nil || err2 != nil || groupID <= 0 || uid <= 0 {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	if !d.canManageGroup(user, groupID) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限管理这个组")
		return
	}
	if err := d.Store.RemoveGroupMember(r.Context(), groupID, uid); err != nil {
		d.Logger.Error("移除组成员失败", "error", err)
		d.renderGroups(w, r, user, "移除成员失败", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/groups?g="+strconv.FormatInt(groupID, 10), http.StatusSeeOther)
}

func (d Deps) handleGroupAddTeacher(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !user.HasPermission(domain.PermAdminUsers) {
		d.renderErrorPage(w, http.StatusForbidden, "只有管理员可以分配教师")
		return
	}
	groupID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || groupID <= 0 {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	group, err := d.Store.GroupByID(r.Context(), groupID)
	if err != nil {
		d.Logger.Error("读取组失败", "error", err)
		d.renderGroups(w, r, user, "读取组失败", http.StatusInternalServerError)
		return
	}
	if group == nil {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	if err := r.ParseForm(); err != nil {
		d.renderGroups(w, r, user, "请求内容格式不正确", http.StatusBadRequest)
		return
	}
	seen := map[string]bool{}
	var usernames []string
	for _, raw := range r.PostForm["username"] {
		name := strings.TrimSpace(raw)
		if name != "" && !seen[name] {
			seen[name] = true
			usernames = append(usernames, name)
		}
	}
	if len(usernames) == 0 {
		d.renderGroups(w, r, user, "请选择要添加的教师", http.StatusBadRequest)
		return
	}
	targets := make([]*domain.User, 0, len(usernames))
	for _, username := range usernames {
		target, err := d.Store.FindUserByUsername(r.Context(), username)
		if err != nil {
			d.Logger.Error("读取用户失败", "username", username, "error", err)
			d.renderGroups(w, r, user, "读取账号失败", http.StatusInternalServerError)
			return
		}
		if target == nil {
			d.renderGroups(w, r, user, "找不到账号「"+username+"」", http.StatusBadRequest)
			return
		}
		targets = append(targets, target)
	}
	for _, target := range targets {
		if err := d.Store.AddGroupTeacher(r.Context(), groupID, target.ID); err != nil {
			d.Logger.Error("分配组教师失败", "error", err)
			d.renderGroups(w, r, user, "分配教师失败", http.StatusInternalServerError)
			return
		}
	}
	http.Redirect(w, r, "/groups?g="+strconv.FormatInt(groupID, 10), http.StatusSeeOther)
}

func (d Deps) handleGroupRemoveTeacher(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !user.HasPermission(domain.PermAdminUsers) {
		d.renderErrorPage(w, http.StatusForbidden, "只有管理员可以分配教师")
		return
	}
	groupID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	uid, err2 := strconv.ParseInt(r.PathValue("uid"), 10, 64)
	if err != nil || err2 != nil || groupID <= 0 || uid <= 0 {
		d.renderErrorPage(w, http.StatusNotFound, "组不存在")
		return
	}
	if err := d.Store.RemoveGroupTeacher(r.Context(), groupID, uid); err != nil {
		d.Logger.Error("撤销组教师失败", "error", err)
		d.renderGroups(w, r, user, "撤销教师失败", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/groups?g="+strconv.FormatInt(groupID, 10), http.StatusSeeOther)
}
