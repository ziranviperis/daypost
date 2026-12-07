package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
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
	server  *httptest.Server
	store   *store.Store
	db      *sql.DB
	dataDir string
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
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
	hash, err := hasher.Hash(testPassword)
	if err != nil {
		t.Fatalf("计算口令哈希失败: %v", err)
	}
	if _, err := st.CreateUser(context.Background(), store.CreateUserParams{
		Username:     "tester",
		DisplayName:  "测试员",
		PasswordHash: hash,
		PasswordAlgo: auth.Algorithm,
		RoleCode:     domain.RoleAdmin,
		OrgUnitID:    &orgID,
	}); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}

	files, err := report.NewFiles(dataDir)
	if err != nil {
		t.Fatalf("初始化文件存储失败: %v", err)
	}

	reports := &report.Service{
		Store:    st,
		Files:    files,
		Clock:    clock.Fixed{T: now},
		Location: shanghai,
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
		Web:          bundle,
		Clock:        clock.Fixed{T: now},
		Logger:       testLogger(),
		Version:      "test",
		SecureCookie: false,
	})

	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	return &harness{server: server, store: st, db: db, dataDir: dataDir}
}

func (h *harness) client(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("创建 cookie jar 失败: %v", err)
	}
	return &http.Client{Jar: jar, Timeout: 10 * time.Second}
}

type errorEnvelope struct {
	Error struct {
		Code string            `json:"code"`
		Meta map[string]string `json:"meta"`
	} `json:"error"`
}

func (h *harness) do(t *testing.T, client *http.Client, method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("序列化请求体失败: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}

	request, err := http.NewRequest(method, h.server.URL+path, reader)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		request.Header.Set("X-Requested-With", "daypost")
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	t.Cleanup(func() { response.Body.Close() })

	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}
	return response, payload
}

func (h *harness) login(t *testing.T, client *http.Client) map[string]any {
	t.Helper()
	response, payload := h.do(t, client, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "tester",
		"password": testPassword,
	}, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("登录失败: %d %s", response.StatusCode, payload)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("解析登录响应失败: %v", err)
	}
	return decoded
}

func TestLoginRequired(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)

	response, payload := h.do(t, client, http.MethodGet, "/api/v1/reports/today", nil, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未登录访问应返回 401，实际 %d", response.StatusCode)
	}

	var envelope errorEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("解析错误响应失败: %v", err)
	}
	if envelope.Error.Code != domain.CodeUnauthorized {
		t.Errorf("错误码 = %q，期望 %q", envelope.Error.Code, domain.CodeUnauthorized)
	}
}

func TestLoginWithWrongPassword(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)

	response, payload := h.do(t, client, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "tester",
		"password": "wrong",
	}, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错误口令应返回 401，实际 %d %s", response.StatusCode, payload)
	}

	var envelope errorEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("解析错误响应失败: %v", err)
	}
	if envelope.Error.Code != domain.CodeInvalidCredentials {
		t.Errorf("错误码 = %q", envelope.Error.Code)
	}
}

func TestLoginSetsHttpOnlyCookieAndMeReturnsRole(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)

	login := h.login(t, client)
	user := login["user"].(map[string]any)
	role := user["role"].(map[string]any)

	if role["name"] != "系统管理员" {
		t.Errorf("角色名应来自 roles 表，实际 %v", role["name"])
	}
	permissions, _ := user["permissions"].([]any)
	if len(permissions) == 0 {
		t.Error("应返回权限列表")
	}

	response, payload := h.do(t, client, http.MethodGet, "/api/v1/auth/me", nil, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("读取当前用户失败: %d %s", response.StatusCode, payload)
	}

	// Cookie 必须是 HttpOnly
	response, _ = h.do(t, client, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": "tester",
		"password": testPassword,
	}, nil)
	setCookie := response.Header.Get("Set-Cookie")
	if !strings.Contains(setCookie, "HttpOnly") {
		t.Errorf("会话 Cookie 应设置 HttpOnly，实际 %q", setCookie)
	}
	if !strings.Contains(setCookie, auth.CookieName) {
		t.Errorf("会话 Cookie 名称不正确: %q", setCookie)
	}
}

func TestTodayReportHasFieldsFromDatabase(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client)

	response, payload := h.do(t, client, http.MethodGet, "/api/v1/reports/today", nil, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("读取今日报告失败: %d %s", response.StatusCode, payload)
	}

	var view struct {
		Date   string `json:"date"`
		Today  string `json:"today"`
		Fields []struct {
			Key      string `json:"key"`
			Label    string `json:"label"`
			Required bool   `json:"required"`
		} `json:"fields"`
		Report any               `json:"report"`
		Blocks map[string]string `json:"blocks"`
	}
	if err := json.Unmarshal(payload, &view); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}

	if view.Date != "2026-12-07" {
		t.Errorf("日期 = %q，期望 2026-12-07", view.Date)
	}
	if len(view.Fields) != 4 {
		t.Fatalf("字段数量 = %d，期望 4", len(view.Fields))
	}

	wantLabels := []string{"我今天的训练计划", "我今天的训练内容", "我今天的训练问题", "我今天的训练总结"}
	for i, want := range wantLabels {
		if view.Fields[i].Label != want {
			t.Errorf("第 %d 个字段标签 = %q，期望 %q", i, view.Fields[i].Label, want)
		}
	}
	if view.Report != nil {
		t.Error("尚未提交时 report 应为 null")
	}
}

func TestSubmitValidationErrorCarriesField(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client)

	response, payload := h.do(t, client, http.MethodPost, "/api/v1/reports/2026-12-07/submit", map[string]any{
		"blocks": map[string]string{"training_plan": "", "training_content": "x", "training_issue": "y", "training_summary": "z"},
	}, nil)
	if response.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("缺必填项应返回 422，实际 %d %s", response.StatusCode, payload)
	}

	var envelope errorEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("解析错误响应失败: %v", err)
	}
	if envelope.Error.Code != domain.CodeFieldRequired {
		t.Errorf("错误码 = %q", envelope.Error.Code)
	}
	if envelope.Error.Meta["field"] != "training_plan" {
		t.Errorf("meta.field = %q", envelope.Error.Meta["field"])
	}
}

func TestSubmitThenReadBack(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client)

	blocks := map[string]string{
		"training_plan":    "深蹲 5×5 @ 100kg",
		"training_content": "全部完成",
		"training_issue":   "左膝略不适",
		"training_summary": "下次减 5kg",
	}

	response, payload := h.do(t, client, http.MethodPost, "/api/v1/reports/2026-12-07/submit", map[string]any{"blocks": blocks}, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("提交失败: %d %s", response.StatusCode, payload)
	}

	var view struct {
		Report *struct {
			Version  int    `json:"version"`
			FillType string `json:"fill_type"`
			Status   string `json:"status"`
		} `json:"report"`
		Blocks map[string]string `json:"blocks"`
	}
	if err := json.Unmarshal(payload, &view); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if view.Report == nil || view.Report.Version != 1 {
		t.Fatalf("提交后应返回版本 1，实际 %+v", view.Report)
	}
	if view.Report.FillType != domain.FillOnTime {
		t.Errorf("fill_type = %q", view.Report.FillType)
	}
	if view.Blocks["training_plan"] != blocks["training_plan"] {
		t.Errorf("返回正文与提交不一致: %q", view.Blocks["training_plan"])
	}

	// 重新读取，确认落库
	response, payload = h.do(t, client, http.MethodGet, "/api/v1/reports/2026-12-07", nil, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("读取失败: %d %s", response.StatusCode, payload)
	}
	if err := json.Unmarshal(payload, &view); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if view.Blocks["training_summary"] != blocks["training_summary"] {
		t.Errorf("回读正文不一致: %q", view.Blocks["training_summary"])
	}
}

func TestCSRFGuardRejectsMissingHeader(t *testing.T) {
	h := newHarness(t)
	client := h.client(t)
	h.login(t, client)

	request, err := http.NewRequest(http.MethodPost, h.server.URL+"/api/v1/reports/2026-12-07/submit",
		strings.NewReader(`{"blocks":{}}`))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("缺少 X-Requested-With 应返回 403，实际 %d", response.StatusCode)
	}
}

func TestIndexInjectsStringsAndHasNoHardcodedCopy(t *testing.T) {
	h := newHarness(t)

	response, payload := h.do(t, http.DefaultClient, http.MethodGet, "/", nil, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("首页应返回 200，实际 %d", response.StatusCode)
	}

	body := string(payload)
	if !strings.Contains(body, `id="daypost-boot"`) {
		t.Fatal("首页应注入启动数据块")
	}
	if !strings.Contains(body, "登录") {
		t.Error("启动数据中应包含界面文案")
	}
	// 字段标签不应出现在静态 HTML 里（由接口按数据库下发）
	if strings.Contains(body, "我今天的训练计划") {
		t.Error("字段标签不应硬编码在首页中")
	}
	if contains := response.Header.Get("Content-Security-Policy"); contains == "" {
		t.Error("应设置 CSP 响应头")
	}
}

func TestHealth(t *testing.T) {
	h := newHarness(t)

	response, payload := h.do(t, http.DefaultClient, http.MethodGet, "/api/v1/healthz", nil, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("健康检查失败: %d", response.StatusCode)
	}
	if !strings.Contains(string(payload), `"ok"`) {
		t.Errorf("健康检查响应异常: %s", payload)
	}
}

func TestUnknownAPIPathReturnsJSON404(t *testing.T) {
	h := newHarness(t)

	response, payload := h.do(t, http.DefaultClient, http.MethodGet, "/api/v1/nope", nil, nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("未知接口应返回 404，实际 %d", response.StatusCode)
	}
	if !strings.Contains(response.Header.Get("Content-Type"), "application/json") {
		t.Errorf("Content-Type = %q", response.Header.Get("Content-Type"))
	}
	var envelope errorEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("解析错误响应失败: %v", err)
	}
	if envelope.Error.Code != domain.CodeNotFound {
		t.Errorf("错误码 = %q", envelope.Error.Code)
	}
}

func TestAssetsAreServed(t *testing.T) {
	h := newHarness(t)

	for _, asset := range []string{"/assets/app.js", "/assets/styles.css", "/assets/views/report.js"} {
		response, payload := h.do(t, http.DefaultClient, http.MethodGet, asset, nil, nil)
		if response.StatusCode != http.StatusOK {
			t.Errorf("%s 应可访问，实际 %d", asset, response.StatusCode)
		}
		if len(payload) == 0 {
			t.Errorf("%s 内容为空", asset)
		}
	}
}
