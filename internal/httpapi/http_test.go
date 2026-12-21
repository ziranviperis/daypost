package httpapi_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"daypost/internal/auth"
	"daypost/internal/clock"
	"daypost/internal/domain"
	"daypost/internal/httpapi"
	"daypost/internal/report"
	"daypost/internal/storage"
	"daypost/internal/store"
	"daypost/internal/webui"
)

var shanghai = mustLocation("Asia/Shanghai")

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

const testPassword = "test-password-123"

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

type harness struct {
	server      *httptest.Server
	store       *store.Store
	db          *sql.DB
	dataDir     string
	attachments *report.AttachmentService
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	now := time.Date(2026, 12, 8, 10, 0, 0, 0, shanghai)
	dataDir := t.TempDir()

	db, err := storage.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	if err := storage.Migrate(context.Background(), db); err != nil {
		t.Fatalf("执行迁移失败: %v", err)
	}

	st := store.New(db)
	hasher := auth.NewHasher()

	orgID, err := st.RootOrgUnitID(context.Background())
	if err != nil {
		t.Fatalf("读取组织失败: %v", err)
	}
	for _, account := range []struct {
		username string
		role     string
	}{
		{"stu1", domain.RoleStudent},
		{"teacher1", domain.RoleTeacher},
	} {
		hash, hashErr := hasher.Hash(testPassword)
		if hashErr != nil {
			t.Fatalf("计算口令哈希失败: %v", hashErr)
		}
		if _, err := st.CreateUser(context.Background(), store.CreateUserParams{
			Username:     account.username,
			DisplayName:  account.username,
			PasswordHash: hash,
			PasswordAlgo: auth.Algorithm,
			RoleCode:     account.role,
			OrgUnitID:    &orgID,
		}); err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
	}

	files, err := report.NewFiles(dataDir)
	if err != nil {
		t.Fatalf("初始化文件存储失败: %v", err)
	}
	attachments, err := report.NewAttachmentService(st, dataDir)
	if err != nil {
		t.Fatalf("初始化附件服务失败: %v", err)
	}

	reports := &report.Service{
		Store:        st,
		Files:        files,
		Clock:        clock.Fixed{T: now},
		Location:     shanghai,
		BackfillDays: 7,
	}
	bundle, err := webui.New()
	if err != nil {
		t.Fatalf("加载前端资源失败: %v", err)
	}

	router := httpapi.NewRouter(httpapi.Deps{
		Store:        st,
		Sessions:     auth.NewManager(st, clock.Fixed{T: now}, time.Hour),
		Passwords:    hasher,
		Reports:      reports,
		Attachments:  attachments,
		Web:          bundle,
		Clock:        clock.Fixed{T: now},
		Logger:       testLogger(),
		Version:      "test",
		SecureCookie: false,
		AdminUser:    "admin",
	})

	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	return &harness{server: server, store: st, db: db, dataDir: dataDir, attachments: attachments}
}

func (h *harness) client(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("创建 cookie jar 失败: %v", err)
	}
	return &http.Client{
		Jar:     jar,
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (h *harness) get(t *testing.T, client *http.Client, path string) (*http.Response, string) {
	t.Helper()
	response, err := client.Get(h.server.URL + path)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}
	return response, string(body)
}

func (h *harness) postForm(t *testing.T, client *http.Client, path string, form url.Values) (*http.Response, string) {
	t.Helper()
	response, err := client.PostForm(h.server.URL+path, form)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}
	return response, string(body)
}

func (h *harness) login(t *testing.T, client *http.Client, username string) {
	t.Helper()
	response, body := h.postForm(t, client, "/login", url.Values{
		"username": {username},
		"password": {testPassword},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("登录应跳转，实际 %d: %s", response.StatusCode, body)
	}
}

func validForm() url.Values {
	return url.Values{
		"blocks.plan":    {"复习爬虫 3"},
		"blocks.content": {"- 爬虫：基础网址没写上\n- mysql：多表查询要巩固"},
		"blocks.issue":   {"pandas 日期转换没掌握"},
		"blocks.reflect": {"进度有点慢"},
	}
}

func testPNG() []byte {
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		panic(err)
	}
	return png
}

func uploadPNG(t *testing.T, h *harness, client *http.Client) string {
	t.Helper()
	var buf strings.Builder
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", "shot.png")
	if err != nil {
		t.Fatalf("构造表单失败: %v", err)
	}
	if _, err := part.Write(testPNG()); err != nil {
		t.Fatalf("写入图片失败: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("关闭表单失败: %v", err)
	}

	request, err := http.NewRequest(http.MethodPost, h.server.URL+"/upload", strings.NewReader(buf.String()))
	if err != nil {
		t.Fatalf("构造上传请求失败: %v", err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("X-Requested-With", "daypost")
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("上传应成功，实际 %d: %s", response.StatusCode, body)
	}
	var payload struct {
		URL  string `json:"url"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}
	if payload.URL == "" || payload.Name != "shot.png" {
		t.Fatalf("上传响应异常: %+v", payload)
	}
	return payload.URL
}

func TestUnauthenticatedRedirectsToLogin(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)

	response, _ := h.get(t, client, "/")
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/login" {
		t.Fatalf("未登录访问首页应跳 /login，实际 %d %s", response.StatusCode, response.Header.Get("Location"))
	}

	response, body := h.get(t, client, "/login")
	if response.StatusCode != http.StatusOK || !strings.Contains(body, "登录") {
		t.Fatalf("登录页不应正常渲染: %d", response.StatusCode)
	}
}

func TestStudentHomeShowsHeatmapWithoutSubmission(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	response, body := h.get(t, client, "/")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("首页应返回 200，实际 %d", response.StatusCode)
	}
	for _, want := range []string{"报告提交状态", "你今日还未提交报告", "去提交"} {
		if !strings.Contains(body, want) {
			t.Errorf("首页应包含 %q", want)
		}
	}
	if strings.Contains(body, `data-date="2026-12-08" data-status="已提交`) {
		t.Error("尚未提交时热力图不应把今天标成已提交")
	}
}

func TestSubmitThenHomeMarksTheDay(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	response, body := h.postForm(t, client, "/report/2026-12-08", validForm())
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/" {
		t.Fatalf("提交后应跳回首页，实际 %d %s: %s", response.StatusCode, response.Header.Get("Location"), body)
	}

	_, home := h.get(t, client, "/")
	if !strings.Contains(home, "你今日已提交报告") {
		t.Error("提交后首页应显示已提交")
	}
	if !strings.Contains(home, `data-date="2026-12-08" data-status="已提交 · 待评审"`) {
		t.Error("提交后热力图应把今天标成已提交 · 待评审")
	}
	if !strings.Contains(home, "修改报告") {
		t.Error("已提交时应提供修改报告")
	}

	// 报告页应回填已提交内容
	_, raw := h.get(t, client, "/report/2026-12-08")
	if !strings.Contains(raw, "复习爬虫 3") {
		t.Error("报告页应回填已提交内容")
	}
}

func TestBackfillPastDay(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	response, _ := h.postForm(t, client, "/report/2026-12-05", validForm())
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("补交应跳回首页，实际 %d", response.StatusCode)
	}

	_, home := h.get(t, client, "/?d=2026-12-05")
	if !strings.Contains(home, "这一天已提交报告") {
		t.Error("补交后选中该日应显示已提交")
	}
	if !strings.Contains(home, `data-date="2026-12-05" data-status="已提交`) {
		t.Error("补交的日期应在热力图中被标注")
	}
}

func TestUnsubmittedPastDayOffersBackfill(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	_, home := h.get(t, client, "/?d=2026-12-05")
	if !strings.Contains(home, "这一天还未有报告提交") {
		t.Error("未提交的往日应提示没有报告")
	}
	if !strings.Contains(home, "去补交") {
		t.Error("补交窗口内应提供去补交")
	}
}

func TestSubmitValidationShowsFieldError(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	form := validForm()
	form.Set("blocks.content", "   ")
	response, body := h.postForm(t, client, "/report/2026-12-08", form)
	if response.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("缺少必填字段应返回 422，实际 %d", response.StatusCode)
	}
	if !strings.Contains(body, "学习内容") {
		t.Error("错误页应指出缺失的字段")
	}
}

func TestTeacherHomeHasNoStatusCard(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "teacher1")

	response, body := h.get(t, client, "/")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("教师首页应返回 200，实际 %d", response.StatusCode)
	}
	if strings.Contains(body, "报告提交状态") {
		t.Error("非学生首页不应展示报告提交状态卡片")
	}
}

func TestLogoutClearsSession(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	response, _ := h.postForm(t, client, "/logout", url.Values{})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("退出应跳转，实际 %d", response.StatusCode)
	}
	response, _ = h.get(t, client, "/")
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("退出后访问首页应跳登录页，实际 %d", response.StatusCode)
	}
}

func TestDraftSavedForDateAndClearedOnSubmit(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	draftBody := `{"date":"2026-12-08","blocks":{"plan":"草稿计划","content":"草稿内容","issue":"草稿问题","reflect":"草稿反思"}}`
	request, err := http.NewRequest(http.MethodPost, h.server.URL+"/draft", strings.NewReader(draftBody))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Requested-With", "daypost")
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("保存草稿失败: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("保存草稿应返回 200，实际 %d", response.StatusCode)
	}

	_, body := h.get(t, client, "/report/2026-12-08")
	if !strings.Contains(body, "草稿计划") || !strings.Contains(body, "草稿反思") {
		t.Error("打开草稿所属日期时应回填草稿")
	}
	_, other := h.get(t, client, "/report/2026-12-05")
	if strings.Contains(other, "草稿计划") {
		t.Error("草稿不应出现在其他日期")
	}

	// 提交后对应日期的草稿被清掉
	response, body = h.postForm(t, client, "/report/2026-12-08", validForm())
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("提交应跳转，实际 %d: %s", response.StatusCode, body)
	}
	_, page := h.get(t, client, "/report/2026-12-08")
	if strings.Contains(page, "草稿计划") {
		t.Error("提交后草稿应被清除")
	}
	_, otherPage := h.get(t, client, "/report/2026-12-05")
	if strings.Contains(otherPage, "草稿计划") {
		t.Error("提交后其他日期不应出现草稿")
	}
}

func TestLoginRateLimited(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)

	for i := 0; i < 5; i++ {
		response, _ := h.postForm(t, client, "/login", url.Values{
			"username": {"stu1"},
			"password": {"wrong"},
		})
		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("第 %d 次错误登录应返回 401，实际 %d", i+1, response.StatusCode)
		}
	}
	response, body := h.postForm(t, client, "/login", url.Values{
		"username": {"stu1"},
		"password": {testPassword},
	})
	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("连续失败 5 次后应被限速 429，实际 %d: %s", response.StatusCode, body)
	}
}

func (h *harness) createGroup(t *testing.T, name string) int64 {
	t.Helper()
	rootID, err := h.store.RootOrgUnitID(context.Background())
	if err != nil {
		t.Fatalf("读取组织失败: %v", err)
	}
	id, err := h.store.CreateGroup(context.Background(), rootID, name)
	if err != nil {
		t.Fatalf("创建组失败: %v", err)
	}
	return id
}

func TestTeacherGroupBoardAndReportView(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	groupID := h.createGroup(t, "A 组")
	student, err := h.store.FindUserByUsername(ctx, "stu1")
	if err != nil || student == nil {
		t.Fatalf("读取学生失败: %v", err)
	}
	if err := h.store.AddGroupMember(ctx, groupID, student.ID); err != nil {
		t.Fatalf("添加组成员失败: %v", err)
	}

	teacherClient := h.client(t)
	h.login(t, teacherClient, "teacher1")
	_, home := h.get(t, teacherClient, "/")
	for _, want := range []string{"日报提交情况", "A 组", "stu1", "未提交"} {
		if !strings.Contains(home, want) {
			t.Errorf("教师首页应包含 %q", want)
		}
	}

	studentClient := h.client(t)
	h.login(t, studentClient, "stu1")
	response, _ := h.postForm(t, studentClient, "/report/2026-12-08", validForm())
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("学生提交应成功，实际 %d", response.StatusCode)
	}

	_, home = h.get(t, teacherClient, "/")
	if !strings.Contains(home, "已提交") || !strings.Contains(home, "查看") {
		t.Error("学生提交后教师首页应显示已提交与查看入口")
	}

	response, body := h.get(t, teacherClient, fmt.Sprintf("/reports/%d/2026-12-08", student.ID))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("教师查看学生报告应返回 200，实际 %d", response.StatusCode)
	}
	if !strings.Contains(body, "复习爬虫 3") {
		t.Error("只读报告页应包含学生提交的内容")
	}

	// 另一个学生（无 view.group 权限）不能查看别人的报告
	hasher := auth.NewHasher()
	otherHash, err := hasher.Hash(testPassword)
	if err != nil {
		t.Fatalf("计算口令哈希失败: %v", err)
	}
	if _, err := h.store.CreateUser(ctx, store.CreateUserParams{
		Username:     "stu2",
		DisplayName:  "stu2",
		PasswordHash: otherHash,
		PasswordAlgo: auth.Algorithm,
		RoleCode:     domain.RoleStudent,
	}); err != nil {
		t.Fatalf("创建另一个学生失败: %v", err)
	}
	otherClient := h.client(t)
	h.login(t, otherClient, "stu2")
	response, _ = h.get(t, otherClient, fmt.Sprintf("/reports/%d/2026-12-08", student.ID))
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("学生查看他人报告应 403，实际 %d", response.StatusCode)
	}
}

func TestTeacherCanAddAndRemoveGroupMembers(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	groupID := h.createGroup(t, "A 组")

	teacherClient := h.client(t)
	h.login(t, teacherClient, "teacher1")

	response, _ := h.postForm(t, teacherClient, fmt.Sprintf("/groups/%d/members", groupID), url.Values{
		"username": {"stu1"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("添加成员应成功，实际 %d", response.StatusCode)
	}
	members, err := h.store.GroupMembers(ctx, groupID)
	if err != nil {
		t.Fatalf("读取组成员失败: %v", err)
	}
	if len(members) != 1 || members[0].Username != "stu1" {
		t.Fatalf("组成员应为 stu1，实际 %+v", members)
	}

	student, _ := h.store.FindUserByUsername(ctx, "stu1")
	response, _ = h.postForm(t, teacherClient, fmt.Sprintf("/groups/%d/members/%d/remove", groupID, student.ID), url.Values{})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("移除成员应成功，实际 %d", response.StatusCode)
	}
	members, _ = h.store.GroupMembers(ctx, groupID)
	if len(members) != 0 {
		t.Errorf("移除后组内不应还有成员，实际 %+v", members)
	}

	// 普通学生没有组管理权限
	studentClient := h.client(t)
	h.login(t, studentClient, "stu1")
	response, _ = h.get(t, studentClient, "/groups")
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("学生访问组管理应 403，实际 %d", response.StatusCode)
	}
}

func TestChangePasswordAndSwitchAccount(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	// 改密码后原会话失效，用新密码重新登录
	response, _ := h.postForm(t, client, "/settings/password", url.Values{
		"current": {testPassword},
		"new":     {"new-password-456"},
		"confirm": {"new-password-456"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("改密码应跳转，实际 %d", response.StatusCode)
	}
	response, _ = h.get(t, client, "/")
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("改密码后旧会话应失效，实际 %d", response.StatusCode)
	}

	client2 := h.client(t)
	response, _ = h.postForm(t, client2, "/login", url.Values{
		"username": {"stu1"},
		"password": {"new-password-456"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("新密码应能登录，实际 %d", response.StatusCode)
	}

	// 快捷切换：退出当前账号并跳到带用户名的登录页
	response, _ = h.postForm(t, client2, "/switch", url.Values{"username": {"teacher1"}})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("切换账号应跳转，实际 %d", response.StatusCode)
	}
	if loc := response.Header.Get("Location"); !strings.Contains(loc, "/login?u=teacher1") {
		t.Errorf("切换后应跳到预填用户名的登录页，实际 %q", loc)
	}
	_, loginPage := h.get(t, h.client(t), "/login?u=teacher1")
	if !strings.Contains(loginPage, `value="teacher1"`) {
		t.Error("登录页应预填切换后的用户名")
	}
}

func TestSwitchAccountWithoutPassword(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)

	// 同一浏览器先登录 stu1，再通过「添加账号」登录 teacher1，浏览器会记住两个登录态
	h.login(t, client, "stu1")
	response, addPage := h.get(t, client, "/login?add=1")
	if response.StatusCode != http.StatusOK || !strings.Contains(addPage, "添加账号") {
		t.Fatalf("已登录时应能打开添加账号页，实际 %d", response.StatusCode)
	}
	h.login(t, client, "teacher1")

	_, teacherHome := h.get(t, client, "/")
	if !strings.Contains(teacherHome, "日报提交情况") {
		t.Fatal("当前应以 teacher1 身份访问首页")
	}
	if !strings.Contains(teacherHome, "stu1") {
		t.Error("头像菜单应列出可快捷切换的 stu1")
	}

	// 切换到 stu1：无需密码，直接回首页
	response, _ = h.postForm(t, client, "/switch", url.Values{"username": {"stu1"}})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("快捷切换应跳转，实际 %d", response.StatusCode)
	}
	if loc := response.Header.Get("Location"); loc != "/" {
		t.Fatalf("快捷切换后应直接回首页，实际 %q", loc)
	}
	_, stuHome := h.get(t, client, "/")
	if !strings.Contains(stuHome, "报告提交状态") {
		t.Error("切换后应直接以 stu1 身份进入首页")
	}
	if !strings.Contains(stuHome, "teacher1") {
		t.Error("切换后头像菜单应列出可切回的 teacher1")
	}

	// 再切回 teacher1，依然不需要密码
	response, _ = h.postForm(t, client, "/switch", url.Values{"username": {"teacher1"}})
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/" {
		t.Fatalf("切回 teacher1 应直接回首页，实际 %d %q", response.StatusCode, response.Header.Get("Location"))
	}
	_, teacherHome = h.get(t, client, "/")
	if !strings.Contains(teacherHome, "日报提交情况") {
		t.Error("切回后应以 teacher1 身份进入首页")
	}
}

func TestUploadImageAndFetchIt(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatalf("解码测试图片失败: %v", err)
	}

	var buf strings.Builder
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", "shot.png")
	if err != nil {
		t.Fatalf("构造表单失败: %v", err)
	}
	if _, err := part.Write(png); err != nil {
		t.Fatalf("写入图片失败: %v", err)
	}
	writer.Close()

	request, err := http.NewRequest(http.MethodPost, h.server.URL+"/upload", strings.NewReader(buf.String()))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("X-Requested-With", "daypost")
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("上传应成功，实际 %d", response.StatusCode)
	}

	var payload struct {
		URL  string `json:"url"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("解析上传响应失败: %v", err)
	}
	if payload.URL == "" || payload.Name != "shot.png" {
		t.Fatalf("上传响应异常: %+v", payload)
	}

	imageResponse, body := h.get(t, client, payload.URL)
	if imageResponse.StatusCode != http.StatusOK {
		t.Fatalf("上传后应能读取图片，实际 %d", imageResponse.StatusCode)
	}
	if imageResponse.Header.Get("Content-Type") != "image/png" {
		t.Errorf("图片 Content-Type = %q", imageResponse.Header.Get("Content-Type"))
	}
	if len(body) == 0 {
		t.Error("图片内容为空")
	}
}

func TestTeacherCanViewSubmittedStudentImage(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	groupID := h.createGroup(t, "A 组")
	student, err := h.store.FindUserByUsername(ctx, "stu1")
	if err != nil || student == nil {
		t.Fatalf("读取学生失败: %v", err)
	}
	if err := h.store.AddGroupMember(ctx, groupID, student.ID); err != nil {
		t.Fatalf("加入组失败: %v", err)
	}

	studentClient := h.client(t)
	h.login(t, studentClient, "stu1")
	teacherClient := h.client(t)
	h.login(t, teacherClient, "teacher1")

	imageURL := uploadPNG(t, h, studentClient)

	// 尚未提交时，教师不能读取学生草稿里的图片。
	response, _ := h.get(t, teacherClient, imageURL)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("提交前教师读取学生草稿图片应 403，实际 %d", response.StatusCode)
	}

	form := validForm()
	form.Set("blocks.content", form.Get("blocks.content")+"\n\n![截图]("+imageURL+")")
	response, body := h.postForm(t, studentClient, "/report/2026-12-08", form)
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("学生提交含图报告失败: %d %s", response.StatusCode, body)
	}

	response, body = h.get(t, teacherClient, imageURL)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("提交后教师应能读取图片，实际 %d %s", response.StatusCode, body)
	}
	if response.Header.Get("Content-Type") != "image/png" {
		t.Errorf("图片 Content-Type = %q", response.Header.Get("Content-Type"))
	}
}

func TestLogoutRevokesRememberedAccounts(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")
	h.login(t, client, "teacher1")

	base, err := url.Parse(h.server.URL)
	if err != nil {
		t.Fatalf("解析测试地址失败: %v", err)
	}
	tokens := map[string]bool{}
	var accountsCookie string
	for _, c := range client.Jar.Cookies(base) {
		switch c.Name {
		case auth.CookieName:
			tokens[c.Value] = true
		case "daypost_accounts":
			accountsCookie = c.Value
		}
	}
	if accountsCookie == "" {
		t.Fatal("登录两个账号后应存在快捷切换 Cookie")
	}
	raw, err := base64.RawURLEncoding.DecodeString(accountsCookie)
	if err != nil {
		t.Fatalf("解析快捷切换 Cookie 失败: %v", err)
	}
	var accounts []struct {
		U string `json:"u"`
		T string `json:"t"`
	}
	if err := json.Unmarshal(raw, &accounts); err != nil {
		t.Fatalf("解析快捷切换令牌失败: %v", err)
	}
	for _, acc := range accounts {
		tokens[acc.T] = true
	}

	response, _ := h.postForm(t, client, "/logout", url.Values{})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("退出应跳转，实际 %d", response.StatusCode)
	}
	for _, c := range client.Jar.Cookies(base) {
		if c.Name == auth.CookieName || c.Name == "daypost_accounts" {
			t.Errorf("退出后不应保留 Cookie %s", c.Name)
		}
	}

	for token := range tokens {
		other := h.client(t)
		other.Jar.SetCookies(base, []*http.Cookie{{Name: auth.CookieName, Value: token, Path: "/"}})
		response, _ := h.get(t, other, "/")
		if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/login" {
			t.Errorf("退出后旧会话令牌仍可用: status=%d location=%q", response.StatusCode, response.Header.Get("Location"))
		}
	}
}

func TestMustChangePasswordGate(t *testing.T) {
	h := newHarness(t)
	hasher := auth.NewHasher()
	hash, err := hasher.Hash("initial-pass-123")
	if err != nil {
		t.Fatalf("计算口令哈希失败: %v", err)
	}
	if _, err := h.store.CreateUser(context.Background(), store.CreateUserParams{
		Username:           "newstudent",
		DisplayName:        "新学生",
		PasswordHash:       hash,
		PasswordAlgo:       auth.Algorithm,
		RoleCode:           domain.RoleStudent,
		MustChangePassword: true,
	}); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}

	client := h.client(t)
	response, _ := h.postForm(t, client, "/login", url.Values{
		"username": {"newstudent"},
		"password": {"initial-pass-123"},
	})
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/settings?force=1" {
		t.Fatalf("首次登录应跳强制改密页，实际 %d %q", response.StatusCode, response.Header.Get("Location"))
	}
	response, _ = h.get(t, client, "/")
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/settings?force=1" {
		t.Fatalf("未改密访问首页应被拦截，实际 %d %q", response.StatusCode, response.Header.Get("Location"))
	}
	response, body := h.get(t, client, "/settings?force=1")
	if response.StatusCode != http.StatusOK || !strings.Contains(body, "首次登录必须修改初始密码") {
		t.Fatalf("设置页应显示强制改密提示，实际 %d", response.StatusCode)
	}
	response, _ = h.postForm(t, client, "/settings/password", url.Values{
		"current": {"initial-pass-123"},
		"new":     {"brand-new-pass-456"},
		"confirm": {"brand-new-pass-456"},
	})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("修改密码失败: %d", response.StatusCode)
	}
	response, _ = h.postForm(t, client, "/login", url.Values{
		"username": {"newstudent"},
		"password": {"brand-new-pass-456"},
	})
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/" {
		t.Fatalf("改密后应正常登录，实际 %d %q", response.StatusCode, response.Header.Get("Location"))
	}
	response, _ = h.get(t, client, "/")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("改密后首页应可访问，实际 %d", response.StatusCode)
	}
}

func TestDiscardDraft(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client, "stu1")

	draftBody := `{"date":"2026-12-08","blocks":{"plan":"待丢弃草稿","content":"草稿内容"}}`
	request, err := http.NewRequest(http.MethodPost, h.server.URL+"/draft", strings.NewReader(draftBody))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Requested-With", "daypost")
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("保存草稿失败: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("保存草稿应成功，实际 %d", response.StatusCode)
	}

	response, _ = h.postForm(t, client, "/draft/delete", url.Values{"date": {"2026-12-08"}})
	if response.StatusCode != http.StatusSeeOther {
		t.Fatalf("丢弃草稿应跳转，实际 %d", response.StatusCode)
	}
	_, page := h.get(t, client, "/report/2026-12-08")
	if strings.Contains(page, "待丢弃草稿") {
		t.Error("丢弃后不应再回填草稿")
	}
}

func TestGroupEditAndMembersPages(t *testing.T) {
	h := newHarness(t)
	groupID := h.createGroup(t, "A 组")

	teacherClient := h.client(t)
	h.login(t, teacherClient, "teacher1")

	response, body := h.get(t, teacherClient, fmt.Sprintf("/groups/%d/edit", groupID))
	if response.StatusCode != http.StatusOK || !strings.Contains(body, "编辑分组") {
		t.Fatalf("教师应能打开组编辑页，实际 %d", response.StatusCode)
	}

	_, groupsBody := h.get(t, teacherClient, "/groups")
	if !strings.Contains(groupsBody, "组管理") || !strings.Contains(groupsBody, fmt.Sprintf("/groups/%d/edit", groupID)) {
		t.Error("组管理页应展示组详情与编辑入口")
	}

	response, _ = h.get(t, teacherClient, "/members")
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("教师访问成员管理应 403，实际 %d", response.StatusCode)
	}

	adminClient := h.client(t)
	hasher := auth.NewHasher()
	adminHash, err := hasher.Hash(testPassword)
	if err != nil {
		t.Fatalf("计算管理员口令哈希失败: %v", err)
	}
	if _, err := h.store.CreateUser(context.Background(), store.CreateUserParams{
		Username:     "admin",
		DisplayName:  "admin",
		PasswordHash: adminHash,
		PasswordAlgo: auth.Algorithm,
		RoleCode:     domain.RoleAdmin,
	}); err != nil {
		t.Fatalf("创建管理员失败: %v", err)
	}
	h.login(t, adminClient, "admin")
	response, body = h.get(t, adminClient, "/members")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("管理员应能打开成员管理页，实际 %d", response.StatusCode)
	}
	for _, want := range []string{"成员管理", "stu1", "teacher1", "超级管理员"} {
		if !strings.Contains(body, want) {
			t.Errorf("成员管理页应包含 %q", want)
		}
	}

	// 管理员是独立身份，可与学生身份叠加
	dualHash, err := hasher.Hash(testPassword)
	if err != nil {
		t.Fatalf("计算叠加身份用户口令哈希失败: %v", err)
	}
	dualID, err := h.store.CreateUser(context.Background(), store.CreateUserParams{
		Username:     "dual",
		DisplayName:  "dual",
		PasswordHash: dualHash,
		PasswordAlgo: auth.Algorithm,
		RoleCode:     domain.RoleStudent,
		ExtraRoles:   []string{domain.RoleAdmin},
	})
	if err != nil {
		t.Fatalf("创建叠加身份用户失败: %v", err)
	}
	roles, err := h.store.RolesForUser(context.Background(), dualID)
	if err != nil {
		t.Fatalf("读取叠加身份用户角色失败: %v", err)
	}
	if len(roles) != 2 {
		t.Fatalf("叠加身份用户应有 2 个角色，实际 %+v", roles)
	}
}
