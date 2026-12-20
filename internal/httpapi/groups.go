package httpapi

import (
	"context"
	"net/http"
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
	ID      int64
	Name    string
	Members []memberRow
	EditURL string
}

type groupPageData struct {
	baseData
	Groups    []groupListItem
	Detail    *groupDetailView
	Edit      *groupEditData
	CanCreate bool
	Error     string
}

// groupEditData 是「编辑分组」页的数据。
type groupEditData struct {
	baseData
	GroupID          int64
	GroupName        string
	Members          []memberRow
	Teachers         []memberRow
	CanAssignTeacher bool
	BackURL          string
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
			detail = dv
			edit, err = d.loadGroupEditData(r.Context(), user, g.ID, g.Name)
			if err != nil {
				return nil, nil, nil, err
			}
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
	data := groupPageData{
		baseData:  d.base(r, user, "组管理", "groups"),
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

	data := &groupEditData{
		GroupID:          groupID,
		GroupName:        groupName,
		CanAssignTeacher: user.HasPermission(domain.PermAdminUsers),
		BackURL:          "/groups?g=" + strconv.FormatInt(groupID, 10),
	}
	for _, m := range members {
		data.Members = append(data.Members, memberRow{
			UserID: m.ID, Username: m.Username, DisplayName: m.DisplayName,
			Avatar: webui.AvatarSVG(m.Username),
		})
	}
	for _, t := range teachers {
		data.Teachers = append(data.Teachers, memberRow{
			UserID: t.ID, Username: t.Username, DisplayName: t.DisplayName,
			Avatar: webui.AvatarSVG(t.Username),
		})
	}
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

	username := strings.TrimSpace(r.PostFormValue("username"))
	if username == "" {
		d.renderGroups(w, r, user, "请输入要添加的账号", http.StatusBadRequest)
		return
	}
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
	if err := d.Store.AddGroupMember(r.Context(), groupID, target.ID); err != nil {
		d.Logger.Error("添加组成员失败", "error", err)
		d.renderGroups(w, r, user, "添加成员失败", http.StatusInternalServerError)
		return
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
	username := strings.TrimSpace(r.PostFormValue("username"))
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
	if err := d.Store.AddGroupTeacher(r.Context(), groupID, target.ID); err != nil {
		d.Logger.Error("分配组教师失败", "error", err)
		d.renderGroups(w, r, user, "分配教师失败", http.StatusInternalServerError)
		return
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
