package httpapi_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"html"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"daypost/internal/auth"
	"daypost/internal/domain"
	"daypost/internal/store"
)

func createAdminClient(t *testing.T, h *harness) *http.Client {
	t.Helper()
	hasher := auth.NewHasher()
	hash, err := hasher.Hash(testPassword)
	if err != nil {
		t.Fatalf("计算管理员口令哈希失败: %v", err)
	}
	if _, err := h.store.CreateUser(context.Background(), store.CreateUserParams{
		Username:     "admin",
		DisplayName:  "管理员",
		PasswordHash: hash,
		PasswordAlgo: auth.Algorithm,
		RoleCode:     domain.RoleAdmin,
	}); err != nil {
		t.Fatalf("创建管理员失败: %v", err)
	}
	client := h.client(t)
	h.login(t, client, "admin")
	return client
}

func createTestUser(t *testing.T, h *harness, username, displayName, role string, orgUnitID *int64) int64 {
	t.Helper()
	hasher := auth.NewHasher()
	hash, err := hasher.Hash(testPassword)
	if err != nil {
		t.Fatalf("计算口令哈希失败: %v", err)
	}
	params := store.CreateUserParams{
		Username:     username,
		DisplayName:  displayName,
		PasswordHash: hash,
		PasswordAlgo: auth.Algorithm,
		RoleCode:     role,
		OrgUnitID:    orgUnitID,
	}
	if role == domain.RoleTeacher && orgUnitID != nil {
		params.RoleGroupID = orgUnitID
		params.OrgUnitID = nil
	}
	id, err := h.store.CreateUser(context.Background(), params)
	if err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	return id
}

func TestMemberCreateUpdateDisableAndDelete(t *testing.T) {
	h := newHarness(t)
	admin := createAdminClient(t, h)
	ctx := context.Background()
	groupID := h.createGroup(t, "A 组")

	response, _ := h.postForm(t, admin, "/members", url.Values{
		"username":     {"alice"},
		"display_name": {"张三"},
		"password":     {"alice-pass-1"},
		"role":         {domain.RoleStudent},
		"group":        {fmt.Sprint(groupID)},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("创建用户应成功，实际 %d", response.StatusCode)
	}
	alice, err := h.store.FindUserByUsername(ctx, "alice")
	if err != nil || alice == nil {
		t.Fatalf("读取新用户失败: %v", err)
	}
	if alice.OrgUnitID == nil || *alice.OrgUnitID != groupID {
		t.Errorf("新学生应属于 A 组，实际 %+v", alice.OrgUnitID)
	}

	// 新用户可以用创建的密码登录，但首次登录必须先修改初始密码
	aliceClient := h.client(t)
	response, _ = h.postForm(t, aliceClient, "/login", url.Values{
		"username": {"alice"},
		"password": {"alice-pass-1"},
	})
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/settings?force=1" {
		t.Fatalf("新用户首次登录应跳转强制改密页，实际 %d %q", response.StatusCode, response.Header.Get("Location"))
	}
	response, _ = h.postForm(t, aliceClient, "/settings/password", url.Values{
		"current": {"alice-pass-1"},
		"new":     {"alice-pass-2"},
		"confirm": {"alice-pass-2"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("首次改密应成功，实际 %d", response.StatusCode)
	}
	response, _ = h.postForm(t, aliceClient, "/login", url.Values{
		"username": {"alice"},
		"password": {"alice-pass-2"},
	})
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/" {
		t.Fatalf("改密后应能正常登录，实际 %d %q", response.StatusCode, response.Header.Get("Location"))
	}

	// 编辑资料、授予管理员身份（不在这里修改密码）
	response, _ = h.postForm(t, admin, fmt.Sprintf("/members/%d", alice.ID), url.Values{
		"display_name": {"李四"},
		"role":         {domain.RoleStudent},
		"group":        {fmt.Sprint(groupID)},
		"status":       {domain.UserActive},
		"is_admin":     {"1"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("更新用户应成功，实际 %d", response.StatusCode)
	}
	updated, err := h.store.UserByID(ctx, alice.ID)
	if err != nil || updated == nil {
		t.Fatalf("读取更新后用户失败: %v", err)
	}
	if updated.DisplayName != "李四" || !updated.HasRole(domain.RoleStudent) || !updated.HasRole(domain.RoleAdmin) {
		t.Errorf("更新后用户资料/身份不正确: %+v", updated)
	}
	// 仅编辑资料不应使已有登录态失效
	response, _ = h.get(t, aliceClient, "/")
	if response.StatusCode != http.StatusOK {
		t.Errorf("仅编辑资料不应使旧会话失效，实际 %d", response.StatusCode)
	}

	// 禁用账号
	response, _ = h.postForm(t, admin, fmt.Sprintf("/members/%d", alice.ID), url.Values{
		"display_name": {"李四"},
		"role":         {domain.RoleStudent},
		"group":        {fmt.Sprint(groupID)},
		"status":       {domain.UserDisabled},
		"is_admin":     {"1"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("禁用用户应成功，实际 %d", response.StatusCode)
	}
	disabledClient := h.client(t)
	response, _ = h.postForm(t, disabledClient, "/login", url.Values{
		"username": {"alice"},
		"password": {"alice-pass-2"},
	})
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("禁用用户不应能登录，实际 %d", response.StatusCode)
	}

	// 删除用户
	response, _ = h.postForm(t, admin, fmt.Sprintf("/members/%d/delete", alice.ID), url.Values{})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("删除用户应成功，实际 %d", response.StatusCode)
	}
	if gone, _ := h.store.FindUserByUsername(ctx, "alice"); gone != nil {
		t.Error("删除后用户仍然存在")
	}

	// 超级管理员账号受保护
	adminUser, _ := h.store.FindUserByUsername(ctx, "admin")
	response, _ = h.postForm(t, admin, fmt.Sprintf("/members/%d", adminUser.ID), url.Values{
		"display_name": {"被改"},
		"role":         {domain.RoleStudent},
		"status":       {domain.UserActive},
	})
	if response.StatusCode == http.StatusSeeOther {
		t.Error("超级管理员不应能通过成员管理修改")
	}
	response, _ = h.postForm(t, admin, fmt.Sprintf("/members/%d/delete", adminUser.ID), url.Values{})
	if response.StatusCode == http.StatusSeeOther {
		t.Error("超级管理员不应能被删除")
	}
}

func TestTeacherCanBeCreatedWithMultipleGroups(t *testing.T) {
	h := newHarness(t)
	admin := createAdminClient(t, h)
	ctx := context.Background()
	groupA := h.createGroup(t, "A 组")
	groupB := h.createGroup(t, "B 组")

	response, _ := h.postForm(t, admin, "/members", url.Values{
		"username":     {"multi_teacher"},
		"display_name": {"多组教师"},
		"password":     {"multi-pass-1"},
		"role":         {domain.RoleTeacher},
		"groups":       {fmt.Sprint(groupA), fmt.Sprint(groupB)},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("创建多组教师应成功，实际 %d", response.StatusCode)
	}
	teacher, err := h.store.FindUserByUsername(ctx, "multi_teacher")
	if err != nil || teacher == nil {
		t.Fatalf("读取教师失败: %v", err)
	}
	groups, err := h.store.GroupsForUser(ctx, teacher)
	if err != nil {
		t.Fatalf("读取教师组失败: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("教师应管理 2 个组，实际 %+v", groups)
	}
	seen := map[int64]bool{}
	for _, g := range groups {
		seen[g.ID] = true
	}
	if !seen[groupA] || !seen[groupB] {
		t.Errorf("教师组范围不正确: %+v", groups)
	}

	// 编辑教师资料时提交不带 groups 的更新，已有多个组范围应保留
	response, _ = h.postForm(t, admin, fmt.Sprintf("/members/%d", teacher.ID), url.Values{
		"display_name": {"多组教师改"},
		"role":         {domain.RoleTeacher},
		"status":       {domain.UserActive},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("编辑教师应成功，实际 %d", response.StatusCode)
	}
	updated, _ := h.store.UserByID(ctx, teacher.ID)
	groups, _ = h.store.GroupsForUser(ctx, updated)
	if len(groups) != 2 {
		t.Errorf("编辑教师后不应丢失已有的多个组，实际 %+v", groups)
	}
}

func TestMemberCreateRejectsWeakPassword(t *testing.T) {
	h := newHarness(t)
	admin := createAdminClient(t, h)
	response, body := h.postForm(t, admin, "/members", url.Values{
		"username": {"weakuser"},
		"password": {"short"},
		"role":     {domain.RoleStudent},
	})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("弱密码创建应返回 400，实际 %d", response.StatusCode)
	}
	if !strings.Contains(body, "至少需要 8 个字符") {
		t.Error("应显示统一密码策略错误")
	}
	if u, _ := h.store.FindUserByUsername(context.Background(), "weakuser"); u != nil {
		t.Error("弱密码用户不应被创建")
	}
}

func TestScopedTeacherCannotAddOtherGroupOrNonStudent(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	groupA := h.createGroup(t, "A 组")
	groupB := h.createGroup(t, "B 组")
	_ = createTestUser(t, h, "scoped_teacher", "A 组教师", domain.RoleTeacher, &groupA)
	otherStudentID := createTestUser(t, h, "other_student", "B 组学生", domain.RoleStudent, &groupB)
	otherTeacherID := createTestUser(t, h, "other_teacher", "B 组教师", domain.RoleTeacher, &groupB)
	ungroupedID := createTestUser(t, h, "ungrouped_student", "未分组学生", domain.RoleStudent, nil)

	client := h.client(t)
	h.login(t, client, "scoped_teacher")

	response, _ := h.postForm(t, client, fmt.Sprintf("/groups/%d/members", groupA), url.Values{
		"username": {"other_student"},
	})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("教师不应能把其他组学生拉入本组，实际 %d", response.StatusCode)
	}
	if u, _ := h.store.UserByID(ctx, otherStudentID); u.OrgUnitID == nil || *u.OrgUnitID != groupB {
		t.Errorf("其他组学生归属不应改变: %+v", u.OrgUnitID)
	}

	response, _ = h.postForm(t, client, fmt.Sprintf("/groups/%d/members", groupA), url.Values{
		"username": {"other_teacher"},
	})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("教师不应能把教师账号加入学生组，实际 %d", response.StatusCode)
	}
	if u, _ := h.store.UserByID(ctx, otherTeacherID); u.OrgUnitID != nil {
		t.Errorf("教师账号不应获得学生组归属: %+v", u.OrgUnitID)
	}

	response, _ = h.postForm(t, client, fmt.Sprintf("/groups/%d/members", groupA), url.Values{
		"username": {"ungrouped_student"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("教师应能接收未分组学生，实际 %d", response.StatusCode)
	}
	if u, _ := h.store.UserByID(ctx, ungroupedID); u.OrgUnitID == nil || *u.OrgUnitID != groupA {
		t.Errorf("未分组学生应进入 A 组: %+v", u.OrgUnitID)
	}
}

func TestMemberResetPassword(t *testing.T) {
	h := newHarness(t)
	admin := createAdminClient(t, h)
	studentID := createTestUser(t, h, "reset_stu", "重置测试", domain.RoleStudent, nil)

	studentClient := h.client(t)
	h.login(t, studentClient, "reset_stu")

	response, body := h.postForm(t, admin, fmt.Sprintf("/members/%d/reset-password", studentID), url.Values{})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("重置密码应返回 200，实际 %d", response.StatusCode)
	}
	match := regexp.MustCompile(`新密码为：([A-Za-z0-9]+)`).FindStringSubmatch(body)
	if len(match) < 2 {
		t.Fatalf("重置结果页应显示新密码，实际页面: %s", body)
	}
	newPassword := match[1]

	// 旧会话应失效
	response, _ = h.get(t, studentClient, "/")
	if response.StatusCode != http.StatusSeeOther {
		t.Errorf("重置密码后旧会话应失效，实际 %d", response.StatusCode)
	}
	// 旧密码不能再登录
	oldClient := h.client(t)
	response, _ = h.postForm(t, oldClient, "/login", url.Values{
		"username": {"reset_stu"},
		"password": {testPassword},
	})
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("旧密码应失效，实际 %d", response.StatusCode)
	}
	// 新随机密码可以登录
	newClient := h.client(t)
	response, _ = h.postForm(t, newClient, "/login", url.Values{
		"username": {"reset_stu"},
		"password": {newPassword},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Errorf("新随机密码应能登录，实际 %d", response.StatusCode)
	}
}

func TestMemberBatchOperations(t *testing.T) {
	h := newHarness(t)
	admin := createAdminClient(t, h)
	ctx := context.Background()
	groupA := h.createGroup(t, "A 组")
	groupB := h.createGroup(t, "B 组")
	aID := createTestUser(t, h, "a1", "A 同学", domain.RoleStudent, &groupA)
	bID := createTestUser(t, h, "b1", "B 同学", domain.RoleStudent, &groupB)
	adminUser, _ := h.store.FindUserByUsername(ctx, "admin")

	// 批量禁用（超级管理员被跳过）
	response, _ := h.postForm(t, admin, "/members/batch", url.Values{
		"ids":    {fmt.Sprint(aID), fmt.Sprint(bID), fmt.Sprint(adminUser.ID)},
		"action": {"disable"},
		"group":  {"-1"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("批量禁用应成功，实际 %d", response.StatusCode)
	}
	for _, id := range []int64{aID, bID} {
		u, _ := h.store.UserByID(ctx, id)
		if u.Status != domain.UserDisabled {
			t.Errorf("用户 %d 应被禁用，实际 %s", id, u.Status)
		}
	}
	if u, _ := h.store.UserByID(ctx, adminUser.ID); u.Status != domain.UserActive {
		t.Error("超级管理员不应被批量禁用")
	}

	// 批量启用
	_, _ = h.postForm(t, admin, "/members/batch", url.Values{
		"ids":    {fmt.Sprint(aID), fmt.Sprint(bID)},
		"action": {"enable"},
		"group":  {"-1"},
	})
	if u, _ := h.store.UserByID(ctx, aID); u.Status != domain.UserActive {
		t.Error("批量启用后应为 active")
	}

	// 批量设为学生并改到 A 组
	_, _ = h.postForm(t, admin, "/members/batch", url.Values{
		"ids":    {fmt.Sprint(bID)},
		"action": {"role_student"},
		"group":  {fmt.Sprint(groupA)},
	})
	if u, _ := h.store.UserByID(ctx, bID); u.OrgUnitID == nil || *u.OrgUnitID != groupA {
		t.Errorf("批量改学生组失败: %+v", u.OrgUnitID)
	}

	// 批量设为教师（必须带目标组）
	response, _ = h.postForm(t, admin, "/members/batch", url.Values{
		"ids":    {fmt.Sprint(aID)},
		"action": {"role_teacher"},
		"group":  {"-1"},
	})
	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("批量设教师不带组应 400，实际 %d", response.StatusCode)
	}
	_, _ = h.postForm(t, admin, "/members/batch", url.Values{
		"ids":    {fmt.Sprint(aID)},
		"action": {"role_teacher"},
		"group":  {fmt.Sprint(groupA)},
	})
	u, _ := h.store.UserByID(ctx, aID)
	if !u.HasRole(domain.RoleTeacher) || u.HasRole(domain.RoleStudent) {
		t.Errorf("批量设教师后角色不正确: %+v", u.Roles)
	}
	if u.OrgUnitID != nil {
		t.Errorf("教师不应保留学生组: %+v", u.OrgUnitID)
	}

	// 批量授予/取消管理员身份（不影响基础身份）
	_, _ = h.postForm(t, admin, "/members/batch", url.Values{
		"ids":    {fmt.Sprint(aID)},
		"action": {"grant_admin"},
		"group":  {"-1"},
	})
	u, _ = h.store.UserByID(ctx, aID)
	if !u.HasRole(domain.RoleAdmin) || !u.HasRole(domain.RoleTeacher) {
		t.Errorf("授予管理员后应同时保留教师身份: %+v", u.Roles)
	}
	_, _ = h.postForm(t, admin, "/members/batch", url.Values{
		"ids":    {fmt.Sprint(aID)},
		"action": {"revoke_admin"},
		"group":  {"-1"},
	})
	u, _ = h.store.UserByID(ctx, aID)
	if u.HasRole(domain.RoleAdmin) || !u.HasRole(domain.RoleTeacher) {
		t.Errorf("取消管理员后应只剩教师身份: %+v", u.Roles)
	}
}

func buildSharedStringsXLSX(rows [][]string) ([]byte, error) {
	col := func(i int) string {
		s := ""
		i++
		for i > 0 {
			i--
			s = string(rune('A'+i%26)) + s
			i /= 26
		}
		return s
	}
	var shared []string
	index := map[string]int{}
	idx := func(s string) int {
		if i, ok := index[s]; ok {
			return i
		}
		index[s] = len(shared)
		shared = append(shared, s)
		return index[s]
	}
	var sheetRows strings.Builder
	for r, row := range rows {
		sheetRows.WriteString(fmt.Sprintf(`<row r="%d">`, r+1))
		for c, value := range row {
			sheetRows.WriteString(fmt.Sprintf(`<c r="%s%d" t="s"><v>%d</v></c>`, col(c), r+1, idx(value)))
		}
		sheetRows.WriteString(`</row>`)
	}
	var sst strings.Builder
	sst.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	for _, s := range shared {
		sst.WriteString(`<si><t>` + html.EscapeString(s) + `</t></si>`)
	}
	sst.WriteString(`</sst>`)
	sheet := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + sheetRows.String() + `</sheetData></worksheet>`
	files := map[string]string{
		"[Content_Types].xml":        `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/sharedStrings.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sharedStrings+xml"/></Types>`,
		"_rels/.rels":                `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="学生导入" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       sst.String(),
		"xl/worksheets/sheet1.xml":   sheet,
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func TestMemberImportExcel(t *testing.T) {
	h := newHarness(t)
	admin := createAdminClient(t, h)
	ctx := context.Background()
	groupA := h.createGroup(t, "A 组")
	groupB := h.createGroup(t, "B 组")

	xlsx, err := buildSharedStringsXLSX([][]string{
		{"用户名", "姓名", "初始密码", "组别"},
		{"imp1", "导入一", "imp-pass-1", "A 组"},
		{"imp2", "导入二", "", "B 组"},
		{"imp3", "导入三", "imp-pass-3", ""},
		{"weak", "弱密码", "short", "A 组"},
		{"stu1", "重复", "x", "A 组"},
		{"imp4", "坏组", "x", "不存在组"},
	})
	if err != nil {
		t.Fatalf("生成测试 xlsx 失败: %v", err)
	}

	// 先取一个默认组：A 组；默认密码 default-pass
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("group", fmt.Sprint(groupA))
	_ = mw.WriteField("default_password", "default-pass")
	fw, err := mw.CreateFormFile("file", "students.xlsx")
	if err != nil {
		t.Fatalf("构造上传表单失败: %v", err)
	}
	_, _ = fw.Write(xlsx)
	_ = mw.Close()

	request, err := http.NewRequest(http.MethodPost, h.server.URL+"/members/import", &body)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	request.Header.Set("Content-Type", mw.FormDataContentType())
	response, err := admin.Do(request)
	if err != nil {
		t.Fatalf("导入请求失败: %v", err)
	}
	defer response.Body.Close()
	var respBuf bytes.Buffer
	_, _ = respBuf.ReadFrom(response.Body)
	htmlBody := respBuf.String()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("导入应返回 200，实际 %d", response.StatusCode)
	}
	for _, want := range []string{"导入完成", "成功 3 人", "失败 3 行", "imp1", "imp2", "imp3"} {
		if !strings.Contains(htmlBody, want) {
			t.Errorf("导入结果页应包含 %q", want)
		}
	}
	for _, want := range []string{"已存在", "不存在组", "至少需要 8 个字符"} {
		if !strings.Contains(htmlBody, want) {
			t.Errorf("导入失败明细应包含 %q", want)
		}
	}
	imp1, _ := h.store.FindUserByUsername(ctx, "imp1")
	imp2, _ := h.store.FindUserByUsername(ctx, "imp2")
	imp3, _ := h.store.FindUserByUsername(ctx, "imp3")
	if imp1 == nil || imp2 == nil || imp3 == nil {
		t.Fatalf("导入用户缺失: %+v %+v %+v", imp1, imp2, imp3)
	}
	if imp1.OrgUnitID == nil || *imp1.OrgUnitID != groupA {
		t.Error("imp1 应按组别进入 A 组")
	}
	if imp2.OrgUnitID == nil || *imp2.OrgUnitID != groupB {
		t.Error("imp2 应按组别进入 B 组")
	}
	if imp3.OrgUnitID == nil || *imp3.OrgUnitID != groupA {
		t.Error("imp3 组别为空应使用默认 A 组")
	}
	if _, err := h.store.FindUserByUsername(ctx, "imp4"); err == nil {
		if imp4, _ := h.store.FindUserByUsername(ctx, "imp4"); imp4 != nil {
			t.Error("组别不存在的行不应导入")
		}
	}

	// 模板下载
	response, template := h.get(t, admin, "/members/import/template")
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(template, "PK") {
		t.Errorf("模板下载应返回 xlsx，实际 %d", response.StatusCode)
	}
}

func TestGroupPickerBatchAddUsers(t *testing.T) {
	h := newHarness(t)
	admin := createAdminClient(t, h)
	ctx := context.Background()
	groupA := h.createGroup(t, "A 组")
	groupB := h.createGroup(t, "B 组")
	a1 := createTestUser(t, h, "sa1", "学生甲", domain.RoleStudent, &groupA)
	a2 := createTestUser(t, h, "sa2", "学生乙", domain.RoleStudent, &groupA)
	t2 := createTestUser(t, h, "tb1", "教师乙", domain.RoleTeacher, &groupB)

	_, page := h.get(t, admin, fmt.Sprintf("/groups?g=%d", groupA))
	for _, want := range []string{"添加学生", "member-picker", "搜索用户名或姓名", "学生乙", "sa2", "添加教师", "teacher-picker", "tb1"} {
		if !strings.Contains(page, want) {
			t.Errorf("组编辑弹窗应包含用户选择器内容 %q", want)
		}
	}

	// 通过选择器批量提交多个学生账号
	response, _ := h.postForm(t, admin, fmt.Sprintf("/groups/%d/members", groupA), url.Values{
		"username": {"sa1", "sa2"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("批量添加组成员应成功，实际 %d", response.StatusCode)
	}
	for _, id := range []int64{a1, a2} {
		u, _ := h.store.UserByID(ctx, id)
		if u.OrgUnitID == nil || *u.OrgUnitID != groupA {
			t.Errorf("学生 %d 应加入 A 组", id)
		}
	}

	// 通过选择器批量提交教师账号
	response, _ = h.postForm(t, admin, fmt.Sprintf("/groups/%d/teachers", groupA), url.Values{
		"username": {"tb1"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("添加组教师应成功，实际 %d", response.StatusCode)
	}
	teachers, err := h.store.GroupTeachers(ctx, groupA)
	if err != nil {
		t.Fatalf("读取组教师失败: %v", err)
	}
	found := false
	for _, teacher := range teachers {
		if teacher.ID == t2 {
			found = true
		}
	}
	if !found {
		t.Error("教师 tb1 应被加入 A 组")
	}
}

func TestGroupRenameAndDelete(t *testing.T) {
	h := newHarness(t)
	admin := createAdminClient(t, h)
	ctx := context.Background()
	groupID := h.createGroup(t, "旧组名")
	student := createTestUser(t, h, "stu_g", "组学生", domain.RoleStudent, &groupID)
	teacher := createTestUser(t, h, "tea_g", "组教师", domain.RoleTeacher, &groupID)

	response, _ := h.postForm(t, admin, fmt.Sprintf("/groups/%d", groupID), url.Values{"name": {"新组名"}})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("重命名组应成功，实际 %d", response.StatusCode)
	}
	group, _ := h.store.GroupByID(ctx, groupID)
	if group == nil || group.Name != "新组名" {
		t.Fatalf("组名未更新: %+v", group)
	}

	response, _ = h.postForm(t, admin, fmt.Sprintf("/groups/%d/delete", groupID), url.Values{})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("删除组应成功，实际 %d", response.StatusCode)
	}
	if group, _ := h.store.GroupByID(ctx, groupID); group != nil {
		t.Error("删除后组仍然存在")
	}
	if u, _ := h.store.UserByID(ctx, student); u.OrgUnitID != nil {
		t.Error("删除组后学生应变为未分组")
	}
	// 删除状态也用于避免未使用变量告警
	if teacher == 0 {
		t.Fatal("教师创建失败")
	}
}
