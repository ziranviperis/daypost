package httpapi

import (
	"context"
	"crypto/rand"
	"fmt"
	"html/template"
	"io"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"daypost/internal/auth"
	"daypost/internal/domain"
	"daypost/internal/store"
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
	GroupID     int64
	GroupName   string
	Active      bool
	SuperAdmin  bool
	BaseRole    string
	IsAdmin     bool
}

type importResult struct {
	Total    int
	Success  int
	Failures []string
}

type membersPageData struct {
	baseData
	Rows         []memberUserRow
	Stats        []statTile
	GroupOptions []classOption
	Notice       string
	Error        string
	ImportResult *importResult
}

func (d Deps) isSuperAdmin(u *domain.User) bool {
	return u != nil && d.AdminUser != "" && u.Username == d.AdminUser
}

func memberBaseRole(u *domain.User) string {
	if u.HasRole(domain.RoleTeacher) {
		return domain.RoleTeacher
	}
	return domain.RoleStudent
}

func validUsername(username string) bool {
	if username == "" || len([]rune(username)) > 50 {
		return false
	}
	for _, r := range username {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func parseID(value string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func noticeText(r *http.Request) string {
	query := r.URL.Query()
	switch query.Get("ok") {
	case "created":
		return "用户已创建"
	case "updated":
		return "用户已更新"
	case "deleted":
		return "用户已删除"
	case "batch":
		n := query.Get("n")
		s := query.Get("s")
		msg := "批量操作已完成"
		if n != "" {
			msg = "已处理 " + n + " 名用户"
		}
		if s != "" && s != "0" {
			msg += "，跳过 " + s + " 名"
		}
		return msg
	}
	return ""
}

func (d Deps) requireMemberAdmin(w http.ResponseWriter, r *http.Request, user *domain.User) bool {
	if !user.HasPermission(domain.PermAdminUsers) {
		d.renderErrorPage(w, http.StatusForbidden, "没有权限访问成员管理")
		return false
	}
	return true
}

// buildMembersPageData 读取成员列表、组与角色名，供成员管理页渲染。
func (d Deps) buildMembersPageData(r *http.Request, user *domain.User) (membersPageData, error) {
	users, err := d.Store.ListUsers(r.Context())
	if err != nil {
		return membersPageData{}, err
	}
	groups, err := d.Store.ListGroups(r.Context())
	if err != nil {
		return membersPageData{}, err
	}
	roleNames, err := d.Store.RoleNames(r.Context())
	if err != nil {
		return membersPageData{}, err
	}

	groupName := make(map[int64]string, len(groups))
	base := d.base(r, user, "成员管理", "")
	base.WrapClass = " wrap--members"
	data := membersPageData{baseData: base}
	for _, g := range groups {
		groupName[g.ID] = g.Name
		data.GroupOptions = append(data.GroupOptions, classOption{ID: g.ID, Name: g.Name})
	}

	counts := map[string]int{}
	for _, u := range users {
		baseRole := memberBaseRole(&u)
		row := memberUserRow{
			ID:          u.ID,
			Username:    u.Username,
			DisplayName: u.DisplayName,
			Avatar:      webui.AvatarSVG(u.Username),
			Active:      u.Status == domain.UserActive,
			SuperAdmin:  d.isSuperAdmin(&u),
			BaseRole:    baseRole,
			IsAdmin:     u.HasRole(domain.RoleAdmin),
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

		// 用户所属组：学生看 users.org_unit_id；教师看组范围角色
		groupIDs := map[int64]bool{}
		if u.OrgUnitID != nil {
			groupIDs[*u.OrgUnitID] = true
		}
		for _, role := range u.Roles {
			if role.GroupID != nil {
				groupIDs[*role.GroupID] = true
			}
		}
		var names []string
		for _, g := range groups {
			if !groupIDs[g.ID] {
				continue
			}
			names = append(names, g.Name)
			if row.GroupID == 0 && row.BaseRole == domain.RoleTeacher {
				row.GroupID = g.ID
			}
		}
		if row.BaseRole == domain.RoleStudent && u.OrgUnitID != nil {
			if _, ok := groupName[*u.OrgUnitID]; ok {
				row.GroupID = *u.OrgUnitID
			}
		}
		row.GroupName = strings.Join(names, "、")
		data.Rows = append(data.Rows, row)
	}

	data.Stats = []statTile{
		{Icon: "users", Label: "用户总数", Value: strconv.Itoa(len(users))},
		{Icon: "check", Label: "学生", Value: strconv.Itoa(counts[domain.RoleStudent]), Kind: "ok"},
		{Icon: "users", Label: "教师", Value: strconv.Itoa(counts[domain.RoleTeacher])},
		{Icon: "alert", Label: "管理员", Value: strconv.Itoa(counts[domain.RoleAdmin]), Kind: "warn"},
	}
	return data, nil
}

func (d Deps) renderMembers(w http.ResponseWriter, r *http.Request, user *domain.User, status int, notice, errMsg string, result *importResult) {
	data, err := d.buildMembersPageData(r, user)
	if err != nil {
		d.Logger.Error("读取成员管理数据失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	data.Notice = notice
	data.Error = errMsg
	data.ImportResult = result
	d.renderPage(w, status, "members", data)
}

// handleMembersPage 渲染「成员管理」页。
func (d Deps) handleMembersPage(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.requireMemberAdmin(w, r, user) {
		return
	}
	d.renderMembers(w, r, user, http.StatusOK, noticeText(r), "", nil)
}

func (d Deps) groupExists(ctx context.Context, id int64) (bool, error) {
	if id <= 0 {
		return false, nil
	}
	g, err := d.Store.GroupByID(ctx, id)
	if err != nil {
		return false, err
	}
	return g != nil, nil
}

// handleMemberCreate 处理「添加用户」。
func (d Deps) handleMemberCreate(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.requireMemberAdmin(w, r, user) {
		return
	}
	if err := r.ParseForm(); err != nil {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "请求内容格式不正确", nil)
		return
	}
	username := strings.TrimSpace(r.PostFormValue("username"))
	displayName := strings.TrimSpace(r.PostFormValue("display_name"))
	password := r.PostFormValue("password")
	role := strings.TrimSpace(r.PostFormValue("role"))
	groupID := parseID(r.PostFormValue("group"))
	isAdmin := r.PostFormValue("is_admin") == "1"

	fail := func(msg string) {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", msg, nil)
	}
	if !validUsername(username) {
		fail("用户名不能为空、不能包含空白字符，且不超过 50 个字符")
		return
	}
	if displayName == "" {
		displayName = username
	}
	if len([]rune(displayName)) > 50 {
		fail("显示名不能超过 50 个字符")
		return
	}
	if password == "" {
		fail("请输入初始密码")
		return
	}
	if err := auth.ValidatePassword(password); err != nil {
		fail(err.Error())
		return
	}
	if role != domain.RoleStudent && role != domain.RoleTeacher {
		fail("基础身份只能是学生或教师")
		return
	}
	var selectedGroupIDs []int64
	seenGroups := map[int64]bool{}
	for _, raw := range r.PostForm["groups"] {
		gid := parseID(raw)
		if gid > 0 && !seenGroups[gid] {
			seenGroups[gid] = true
			selectedGroupIDs = append(selectedGroupIDs, gid)
		}
	}
	var teacherGroupIDs []int64
	studentGroupID := groupID
	if role == domain.RoleTeacher {
		teacherGroupIDs = selectedGroupIDs
		if len(teacherGroupIDs) == 0 {
			fail("教师需要选择至少一个所属组")
			return
		}
		for _, gid := range teacherGroupIDs {
			ok, err := d.groupExists(r.Context(), gid)
			if err != nil {
				d.Logger.Error("读取组失败", "error", err)
				d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
				return
			}
			if !ok {
				fail("所选组不存在")
				return
			}
		}
	} else {
		if len(selectedGroupIDs) > 0 {
			studentGroupID = selectedGroupIDs[0]
		}
		if studentGroupID > 0 {
			ok, err := d.groupExists(r.Context(), studentGroupID)
			if err != nil {
				d.Logger.Error("读取组失败", "error", err)
				d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
				return
			}
			if !ok {
				fail("所选组不存在")
				return
			}
		}
	}
	existing, err := d.Store.FindUserByUsername(r.Context(), username)
	if err != nil {
		d.Logger.Error("检查用户名失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if existing != nil {
		fail("用户名已存在")
		return
	}

	hash, err := d.Passwords.Hash(password)
	if err != nil {
		d.Logger.Error("生成口令哈希失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	params := store.CreateUserParams{
		Username:           username,
		DisplayName:        displayName,
		PasswordHash:       hash,
		PasswordAlgo:       auth.Algorithm,
		RoleCode:           role,
		MustChangePassword: true,
	}
	if role == domain.RoleStudent {
		if studentGroupID > 0 {
			params.OrgUnitID = &studentGroupID
		}
	} else {
		params.RoleGroupIDs = teacherGroupIDs
		params.OrgUnitID = nil
	}
	if isAdmin {
		params.ExtraRoles = []string{domain.RoleAdmin}
	}
	if _, err := d.Store.CreateUser(r.Context(), params); err != nil {
		d.Logger.Error("创建用户失败", "error", err)
		fail("创建用户失败，用户名可能已存在")
		return
	}
	d.audit(r, user.ID, "admin.user.create", "user", username)
	http.Redirect(w, r, "/members?ok=created", http.StatusSeeOther)
}

// handleMemberUpdate 处理编辑用户。
func (d Deps) handleMemberUpdate(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.requireMemberAdmin(w, r, user) {
		return
	}
	if err := r.ParseForm(); err != nil {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "请求内容格式不正确", nil)
		return
	}
	id := parseID(r.PathValue("id"))
	if id == 0 {
		d.renderErrorPage(w, http.StatusNotFound, "用户不存在")
		return
	}
	target, err := d.Store.UserByID(r.Context(), id)
	if err != nil {
		d.Logger.Error("读取用户失败", "id", id, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if target == nil {
		d.renderErrorPage(w, http.StatusNotFound, "用户不存在")
		return
	}
	fail := func(msg string) {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", msg, nil)
	}
	if d.isSuperAdmin(target) {
		fail("超级管理员账号不能在这里修改")
		return
	}

	displayName := strings.TrimSpace(r.PostFormValue("display_name"))
	role := strings.TrimSpace(r.PostFormValue("role"))
	groupID := parseID(r.PostFormValue("group"))
	status := strings.TrimSpace(r.PostFormValue("status"))
	isAdmin := r.PostFormValue("is_admin") == "1"

	if displayName == "" {
		displayName = target.Username
	}
	if len([]rune(displayName)) > 50 {
		fail("显示名不能超过 50 个字符")
		return
	}
	if role != domain.RoleStudent && role != domain.RoleTeacher {
		fail("基础身份只能是学生或教师")
		return
	}
	if status != domain.UserActive && status != domain.UserDisabled {
		fail("状态只能是启用或禁用")
		return
	}
	if status == domain.UserDisabled && target.ID == user.ID {
		fail("不能禁用当前登录账号")
		return
	}

	currentBase := memberBaseRole(target)
	hasBothBase := target.HasRole(domain.RoleStudent) && target.HasRole(domain.RoleTeacher)
	roleChanged := role != currentBase || hasBothBase

	var existingTeacherGroups []int64
	for _, ra := range target.Roles {
		if ra.Code == domain.RoleTeacher && ra.GroupID != nil {
			existingTeacherGroups = append(existingTeacherGroups, *ra.GroupID)
		}
	}

	var selectedGroupIDs []int64
	seenGroups := map[int64]bool{}
	for _, raw := range r.PostForm["groups"] {
		gid := parseID(raw)
		if gid > 0 && !seenGroups[gid] {
			seenGroups[gid] = true
			selectedGroupIDs = append(selectedGroupIDs, gid)
		}
	}

	var studentGroupID *int64
	if role == domain.RoleStudent {
		gid := groupID
		if len(selectedGroupIDs) > 0 {
			gid = selectedGroupIDs[0]
		}
		if gid > 0 {
			ok, err := d.groupExists(r.Context(), gid)
			if err != nil {
				d.Logger.Error("读取组失败", "error", err)
				d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
				return
			}
			if !ok {
				fail("所选组不存在")
				return
			}
			studentGroupID = &gid
		}
	}

	var selectedTeacherGroups []int64
	if role == domain.RoleTeacher && roleChanged {
		selectedTeacherGroups = selectedGroupIDs
		if len(selectedTeacherGroups) == 0 {
			selectedTeacherGroups = existingTeacherGroups
		}
		if len(selectedTeacherGroups) == 0 {
			fail("教师需要选择至少一个所属组")
			return
		}
		for _, gid := range selectedTeacherGroups {
			ok, err := d.groupExists(r.Context(), gid)
			if err != nil {
				d.Logger.Error("读取组失败", "error", err)
				d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
				return
			}
			if !ok {
				fail("所选组不存在")
				return
			}
		}
	}

	if roleChanged {
		if role == domain.RoleTeacher {
			first := selectedTeacherGroups[0]
			if err := d.Store.SetBaseRole(r.Context(), target.ID, role, &first); err != nil {
				d.Logger.Error("更新基础身份失败", "user_id", target.ID, "error", err)
				d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
				return
			}
			for _, gid := range selectedTeacherGroups[1:] {
				if err := d.Store.AddGroupTeacher(r.Context(), gid, target.ID); err != nil {
					d.Logger.Error("授予多组教师身份失败", "user_id", target.ID, "group_id", gid, "error", err)
					d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
					return
				}
			}
		} else if err := d.Store.SetBaseRole(r.Context(), target.ID, role, nil); err != nil {
			d.Logger.Error("更新基础身份失败", "user_id", target.ID, "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
	}

	var orgUnitID *int64
	if role == domain.RoleStudent {
		orgUnitID = studentGroupID
	}
	if err := d.Store.UpdateUserProfile(r.Context(), target.ID, displayName, orgUnitID); err != nil {
		d.Logger.Error("更新用户资料失败", "user_id", target.ID, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}

	if isAdmin != target.HasRole(domain.RoleAdmin) {
		if err := d.Store.SetUserAdminRole(r.Context(), target.ID, isAdmin); err != nil {
			d.Logger.Error("更新管理员身份失败", "user_id", target.ID, "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
	}

	if status != target.Status {
		if err := d.Store.SetUserStatus(r.Context(), target.ID, status); err != nil {
			d.Logger.Error("更新用户状态失败", "user_id", target.ID, "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
		if status == domain.UserDisabled {
			if err := d.Store.DeleteSessionsForUser(r.Context(), target.ID); err != nil {
				d.Logger.Warn("清理会话失败", "user_id", target.ID, "error", err)
			}
		}
	}

	d.audit(r, user.ID, "admin.user.update", "user", target.Username)
	http.Redirect(w, r, "/members?ok=updated", http.StatusSeeOther)
}

const resetPasswordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func generateRandomPassword() (string, error) {
	const length = 16
	buf := make([]byte, length)
	for i := range buf {
		index, err := rand.Int(rand.Reader, big.NewInt(int64(len(resetPasswordAlphabet))))
		if err != nil {
			return "", err
		}
		buf[i] = resetPasswordAlphabet[index.Int64()]
	}
	return string(buf), nil
}

// handleMemberResetPassword 将指定用户的密码重置为随机密码，并只在本次页面显示一次。
func (d Deps) handleMemberResetPassword(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.requireMemberAdmin(w, r, user) {
		return
	}
	id := parseID(r.PathValue("id"))
	if id == 0 {
		d.renderErrorPage(w, http.StatusNotFound, "用户不存在")
		return
	}
	target, err := d.Store.UserByID(r.Context(), id)
	if err != nil {
		d.Logger.Error("读取用户失败", "id", id, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if target == nil {
		d.renderErrorPage(w, http.StatusNotFound, "用户不存在")
		return
	}
	if d.isSuperAdmin(target) {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "超级管理员账号不能在这里重置密码", nil)
		return
	}
	if target.ID == user.ID {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "请到「设置」中修改自己的密码", nil)
		return
	}
	password, err := generateRandomPassword()
	if err != nil {
		d.Logger.Error("生成随机密码失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	hash, err := d.Passwords.Hash(password)
	if err != nil {
		d.Logger.Error("生成口令哈希失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if err := d.Store.UpdatePassword(r.Context(), target.ID, hash, auth.Algorithm, true); err != nil {
		d.Logger.Error("更新口令失败", "user_id", target.ID, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if err := d.Store.DeleteSessionsForUser(r.Context(), target.ID); err != nil {
		d.Logger.Warn("清理会话失败", "user_id", target.ID, "error", err)
	}
	d.audit(r, user.ID, "admin.user.reset_password", "user", target.Username)
	notice := fmt.Sprintf("已重置「%s」的密码，新密码为：%s（请转告该用户，登录后到设置中修改）", target.Username, password)
	d.renderMembers(w, r, user, http.StatusOK, notice, "", nil)
}

// handleMemberDelete 处理删除用户（同时清理解锁的报告/附件磁盘文件）。
func (d Deps) handleMemberDelete(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.requireMemberAdmin(w, r, user) {
		return
	}
	id := parseID(r.PathValue("id"))
	if id == 0 {
		d.renderErrorPage(w, http.StatusNotFound, "用户不存在")
		return
	}
	target, err := d.Store.UserByID(r.Context(), id)
	if err != nil {
		d.Logger.Error("读取用户失败", "id", id, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if target == nil {
		d.renderErrorPage(w, http.StatusNotFound, "用户不存在")
		return
	}
	if d.isSuperAdmin(target) {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "超级管理员账号不能删除", nil)
		return
	}
	if target.ID == user.ID {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "不能删除当前登录账号", nil)
		return
	}

	dates, err := d.Store.ReportDatesForUser(r.Context(), id)
	if err != nil {
		d.Logger.Warn("读取用户报告日期失败", "user_id", id, "error", err)
	}
	attachmentPaths, err := d.Store.AttachmentStoragePathsForUser(r.Context(), id)
	if err != nil {
		d.Logger.Warn("读取用户附件路径失败", "user_id", id, "error", err)
	}
	if err := d.Store.DeleteUser(r.Context(), id); err != nil {
		d.Logger.Error("删除用户失败", "user_id", id, "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	if d.Reports != nil && d.Reports.Files != nil {
		if err := d.Reports.Files.RemoveUserFiles(id, dates); err != nil {
			d.Logger.Warn("清理用户报告文件失败", "user_id", id, "error", err)
		}
	}
	if len(attachmentPaths) > 0 {
		referenced, err := d.Store.AttachmentPaths(r.Context())
		if err != nil {
			d.Logger.Warn("读取附件引用失败", "error", err)
		} else {
			for _, path := range attachmentPaths {
				if referenced[path] {
					continue
				}
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					d.Logger.Warn("删除用户附件文件失败", "path", path, "error", err)
				}
			}
		}
	}
	d.audit(r, user.ID, "admin.user.delete", "user", target.Username)
	http.Redirect(w, r, "/members?ok=deleted", http.StatusSeeOther)
}

// handleMemberBatch 处理批量启用/禁用/修改角色。
func (d Deps) handleMemberBatch(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.requireMemberAdmin(w, r, user) {
		return
	}
	if err := r.ParseForm(); err != nil {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "请求内容格式不正确", nil)
		return
	}
	action := strings.TrimSpace(r.PostFormValue("action"))
	groupRaw := strings.TrimSpace(r.PostFormValue("group"))
	groupID := int64(-1)
	if groupRaw != "" {
		parsed, err := strconv.ParseInt(groupRaw, 10, 64)
		if err != nil {
			d.renderMembers(w, r, user, http.StatusBadRequest, "", "目标组参数不正确", nil)
			return
		}
		groupID = parsed
	}
	if action == "role_teacher" && groupID <= 0 {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "批量为教师时需要选择目标组", nil)
		return
	}
	if groupID > 0 {
		ok, err := d.groupExists(r.Context(), groupID)
		if err != nil {
			d.Logger.Error("读取组失败", "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
		if !ok {
			d.renderMembers(w, r, user, http.StatusBadRequest, "", "所选组不存在", nil)
			return
		}
	}
	switch action {
	case "enable", "disable", "grant_admin", "revoke_admin", "role_student", "role_teacher":
	default:
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "请选择批量操作", nil)
		return
	}

	seen := map[int64]bool{}
	var ids []int64
	for _, raw := range r.PostForm["ids"] {
		id := parseID(raw)
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", "请先勾选要操作的用户", nil)
		return
	}

	processed, skipped := 0, 0
	for _, id := range ids {
		target, err := d.Store.UserByID(r.Context(), id)
		if err != nil {
			d.Logger.Error("读取用户失败", "id", id, "error", err)
			skipped++
			continue
		}
		if target == nil || d.isSuperAdmin(target) {
			skipped++
			continue
		}
		if target.ID == user.ID && (action == "disable" || action == "revoke_admin") {
			skipped++
			continue
		}
		switch action {
		case "enable":
			if err := d.Store.SetUserStatus(r.Context(), target.ID, domain.UserActive); err != nil {
				d.Logger.Error("启用用户失败", "user_id", id, "error", err)
				skipped++
				continue
			}
		case "disable":
			if err := d.Store.SetUserStatus(r.Context(), target.ID, domain.UserDisabled); err != nil {
				d.Logger.Error("禁用用户失败", "user_id", id, "error", err)
				skipped++
				continue
			}
			if err := d.Store.DeleteSessionsForUser(r.Context(), target.ID); err != nil {
				d.Logger.Warn("清理会话失败", "user_id", id, "error", err)
			}
		case "grant_admin":
			if err := d.Store.SetUserAdminRole(r.Context(), target.ID, true); err != nil {
				d.Logger.Error("授予管理员失败", "user_id", id, "error", err)
				skipped++
				continue
			}
		case "revoke_admin":
			if err := d.Store.SetUserAdminRole(r.Context(), target.ID, false); err != nil {
				d.Logger.Error("取消管理员失败", "user_id", id, "error", err)
				skipped++
				continue
			}
		case "role_student":
			if err := d.Store.SetBaseRole(r.Context(), target.ID, domain.RoleStudent, nil); err != nil {
				d.Logger.Error("修改基础身份失败", "user_id", id, "error", err)
				skipped++
				continue
			}
			if groupID >= 0 {
				var org *int64
				if groupID > 0 {
					org = &groupID
				}
				if err := d.Store.UpdateUserProfile(r.Context(), target.ID, target.DisplayName, org); err != nil {
					d.Logger.Error("更新所属组失败", "user_id", id, "error", err)
					skipped++
					continue
				}
			}
		case "role_teacher":
			group := groupID
			if err := d.Store.SetBaseRole(r.Context(), target.ID, domain.RoleTeacher, &group); err != nil {
				d.Logger.Error("修改基础身份失败", "user_id", id, "error", err)
				skipped++
				continue
			}
		}
		processed++
	}
	d.audit(r, user.ID, "admin.user.batch", "user", action)
	http.Redirect(w, r, "/members?ok=batch&n="+strconv.Itoa(processed)+"&s="+strconv.Itoa(skipped), http.StatusSeeOther)
}

// handleImportTemplate 下载学生导入 Excel 模板。
func (d Deps) handleImportTemplate(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.requireMemberAdmin(w, r, user) {
		return
	}
	data, err := buildStudentImportTemplate()
	if err != nil {
		d.Logger.Error("生成导入模板失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="daypost-students-template.xlsx"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

// handleMemberImport 解析 Excel 批量导入学生账号。
func (d Deps) handleMemberImport(w http.ResponseWriter, r *http.Request, user *domain.User) {
	if !d.requireMemberAdmin(w, r, user) {
		return
	}
	// 每行口令都要做一次 argon2id（64 MiB / 3 轮），大批量导入可能远超
	// 全局 30 秒写超时；仅对管理员主动发起的导入请求延长到 5 分钟。
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	fail := func(msg string) {
		d.renderMembers(w, r, user, http.StatusBadRequest, "", msg, nil)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		fail("请上传正确的 Excel 文件（不超过 5 MB）")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		fail("请选择要导入的 Excel 文件")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (5<<20)+1))
	if err != nil {
		fail("读取 Excel 文件失败")
		return
	}
	if len(data) > 5<<20 {
		fail("Excel 文件不能超过 5 MB")
		return
	}
	defaultPassword := r.PostFormValue("default_password")
	groupID := parseID(r.PostFormValue("group"))
	if groupID > 0 {
		ok, err := d.groupExists(r.Context(), groupID)
		if err != nil {
			d.Logger.Error("读取组失败", "error", err)
			d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
			return
		}
		if !ok {
			fail("所选默认组不存在")
			return
		}
	}

	rows, err := parseXLSXRows(data)
	if err != nil {
		fail(err.Error())
		return
	}
	result, err := d.importStudentRows(r, rows, defaultPassword, groupID)
	if err != nil {
		d.Logger.Error("导入学生失败", "error", err)
		d.renderErrorPage(w, http.StatusInternalServerError, "服务器内部错误")
		return
	}
	d.audit(r, user.ID, "admin.user.import", "user", "success="+strconv.Itoa(result.Success))
	d.renderMembers(w, r, user, http.StatusOK, "", "", result)
}

// importStudentRows 解析表头并逐行创建学生账号；返回成功数与逐行失败原因。
func (d Deps) importStudentRows(r *http.Request, rows [][]string, defaultPassword string, defaultGroupID int64) (*importResult, error) {
	result := &importResult{}
	if len(rows) == 0 {
		result.Failures = append(result.Failures, "Excel 中没有数据")
		return result, nil
	}

	normalizeHeader := func(s string) string {
		return strings.ToLower(strings.TrimSpace(s))
	}
	headerRow := -1
	cols := map[string]int{}
	for i, row := range rows {
		hasText := false
		for _, value := range row {
			if strings.TrimSpace(value) != "" {
				hasText = true
				break
			}
		}
		if !hasText {
			continue
		}
		for j, value := range row {
			switch normalizeHeader(value) {
			case "用户名", "账号", "username":
				if _, ok := cols["username"]; !ok {
					cols["username"] = j
				}
			case "姓名", "显示名", "name", "display_name", "displayname":
				if _, ok := cols["display_name"]; !ok {
					cols["display_name"] = j
				}
			case "初始密码", "密码", "password":
				if _, ok := cols["password"]; !ok {
					cols["password"] = j
				}
			case "组别", "组", "班级", "group":
				if _, ok := cols["group"]; !ok {
					cols["group"] = j
				}
			}
		}
		if _, ok := cols["username"]; ok {
			headerRow = i
			break
		}
	}
	if headerRow < 0 {
		result.Failures = append(result.Failures, "第一行需要包含表头：用户名、姓名、初始密码、组别")
		return result, nil
	}
	if len(rows)-headerRow-1 > 1000 {
		result.Failures = append(result.Failures, "单次最多导入 1000 行")
		return result, nil
	}

	cell := func(row []string, key string) string {
		idx, ok := cols[key]
		if !ok || idx < 0 || idx >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[idx])
	}

	existingUsers, err := d.Store.ListUsers(r.Context())
	if err != nil {
		return nil, err
	}
	existing := map[string]bool{}
	for _, u := range existingUsers {
		existing[u.Username] = true
	}
	groups, err := d.Store.ListGroups(r.Context())
	if err != nil {
		return nil, err
	}
	groupByName := map[string]int64{}
	for _, g := range groups {
		groupByName[g.Name] = g.ID
	}
	seenInFile := map[string]bool{}

	for i := headerRow + 1; i < len(rows); i++ {
		if err := r.Context().Err(); err != nil {
			result.Failures = append(result.Failures, "导入请求已取消，后续行未处理")
			break
		}
		row := rows[i]
		allEmpty := true
		for _, v := range row {
			if strings.TrimSpace(v) != "" {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			continue
		}
		result.Total++
		rowLabel := "第 " + strconv.Itoa(i+1) + " 行："
		username := cell(row, "username")
		displayName := cell(row, "display_name")
		password := cell(row, "password")
		groupName := cell(row, "group")
		if username == "" {
			result.Failures = append(result.Failures, rowLabel+"用户名不能为空")
			continue
		}
		if !validUsername(username) {
			result.Failures = append(result.Failures, rowLabel+"用户名「"+username+"」格式不正确")
			continue
		}
		if existing[username] || seenInFile[username] {
			result.Failures = append(result.Failures, rowLabel+"用户名「"+username+"」已存在")
			continue
		}
		if displayName == "" {
			displayName = username
		}
		if len([]rune(displayName)) > 50 {
			result.Failures = append(result.Failures, rowLabel+"姓名「"+displayName+"」超过 50 个字符")
			continue
		}
		if password == "" {
			password = defaultPassword
		}
		if password == "" {
			result.Failures = append(result.Failures, rowLabel+"缺少初始密码")
			continue
		}
		gid := defaultGroupID
		if groupName != "" {
			id, ok := groupByName[groupName]
			if !ok {
				result.Failures = append(result.Failures, rowLabel+"组别「"+groupName+"」不存在")
				continue
			}
			gid = id
		}
		if err := auth.ValidatePassword(password); err != nil {
			result.Failures = append(result.Failures, rowLabel+err.Error())
			continue
		}
		hash, err := d.Passwords.Hash(password)
		if err != nil {
			result.Failures = append(result.Failures, rowLabel+"生成密码失败")
			continue
		}
		params := store.CreateUserParams{
			Username:           username,
			DisplayName:        displayName,
			PasswordHash:       hash,
			PasswordAlgo:       auth.Algorithm,
			RoleCode:           domain.RoleStudent,
			MustChangePassword: true,
		}
		if gid > 0 {
			params.OrgUnitID = &gid
		}
		if _, err := d.Store.CreateUser(r.Context(), params); err != nil {
			result.Failures = append(result.Failures, rowLabel+"创建失败（用户名可能已存在）")
			continue
		}
		seenInFile[username] = true
		existing[username] = true
		result.Success++
	}
	if result.Total == 0 {
		result.Failures = append(result.Failures, "Excel 中没有可导入的数据行")
	}
	return result, nil
}
