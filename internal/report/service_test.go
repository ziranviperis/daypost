package report_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"daypost/internal/clock"
	"daypost/internal/domain"
	"daypost/internal/report"
	"daypost/internal/storage"
	"daypost/internal/store"
)

var shanghai = mustLocation("Asia/Shanghai")

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

type fixture struct {
	service *report.Service
	store   *store.Store
	db      *sql.DB
	dataDir string
	user    *domain.User
}

// newFixture 搭建一个使用临时目录与真实迁移的测试环境。
func newFixture(t *testing.T, now time.Time) *fixture {
	t.Helper()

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
	files, err := report.NewFiles(dataDir)
	if err != nil {
		t.Fatalf("初始化文件存储失败: %v", err)
	}

	service := &report.Service{
		Store:        st,
		Files:        files,
		Clock:        clock.Fixed{T: now},
		Location:     shanghai,
		BackfillDays: 7,
	}

	orgID, err := st.RootOrgUnitID(context.Background())
	if err != nil {
		t.Fatalf("读取组织失败: %v", err)
	}

	userID, err := st.CreateUser(context.Background(), store.CreateUserParams{
		Username:     "tester",
		DisplayName:  "测试员",
		PasswordHash: "x",
		PasswordAlgo: "argon2id",
		RoleCode:     domain.RoleStudent,
		OrgUnitID:    &orgID,
	})
	if err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}

	user, err := st.UserByID(context.Background(), userID)
	if err != nil || user == nil {
		t.Fatalf("读取用户失败: %v", err)
	}

	return &fixture{service: service, store: st, db: db, dataDir: dataDir, user: user}
}

func validBlocks() map[string]string {
	return map[string]string{
		"plan":    "上肢推日：卧推 4×8 @ 70kg",
		"content": "卧推 4×8 完成，辅助引体 3×10",
		"issue":   "右肩略有不适",
		"reflect": "整体状态不错，下次加 2.5kg",
	}
}

func TestSubmitOnTimeWritesMarkdown(t *testing.T) {
	// 2026-12-07 10:00 Asia/Shanghai
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	view, err := f.service.Submit(context.Background(), f.user, "2026-12-07", validBlocks())
	if err != nil {
		t.Fatalf("提交失败: %v", err)
	}
	if view.Report == nil {
		t.Fatal("提交后应有报告元数据")
	}
	if view.Report.FillType != domain.FillOnTime {
		t.Errorf("fill_type = %q，期望 %q", view.Report.FillType, domain.FillOnTime)
	}
	if view.Report.Version != 1 {
		t.Errorf("version = %d，期望 1", view.Report.Version)
	}
	if len(view.Fields) != 4 {
		t.Errorf("字段数量 = %d，期望 4（由 report_fields 表决定）", len(view.Fields))
	}

	path := f.service.Files.VersionPath(f.user.ID, "2026-12-07", 1)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("报告文件未落盘: %v", err)
	}
	content := string(raw)
	if want := "## 学习计划 <!-- field:plan -->"; !strings.Contains(content, want) {
		t.Errorf("文件缺少字段小节 %q:\n%s", want, content)
	}
	if want := "上肢推日：卧推 4×8 @ 70kg"; !strings.Contains(content, want) {
		t.Errorf("文件缺少正文 %q", want)
	}
}

func TestResubmitArchivesPreviousVersion(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	if _, err := f.service.Submit(context.Background(), f.user, "2026-12-07", validBlocks()); err != nil {
		t.Fatalf("首次提交失败: %v", err)
	}

	updated := validBlocks()
	updated["reflect"] = "补充：训练后拉伸 10 分钟"
	view, err := f.service.Submit(context.Background(), f.user, "2026-12-07", updated)
	if err != nil {
		t.Fatalf("再次提交失败: %v", err)
	}
	if view.Report.Version != 2 {
		t.Fatalf("version = %d，期望 2", view.Report.Version)
	}

	historyPath := f.service.Files.HistoryPath(f.user.ID, "2026-12-07", 1)
	if _, err := os.Stat(historyPath); err != nil {
		t.Fatalf("历史版本未归档: %v", err)
	}

	var revisions int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM report_revisions`).Scan(&revisions); err != nil {
		t.Fatalf("统计版本记录失败: %v", err)
	}
	if revisions != 2 {
		t.Errorf("版本记录 = %d，期望 2", revisions)
	}

	var reports int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM reports`).Scan(&reports); err != nil {
		t.Fatalf("统计报告失败: %v", err)
	}
	if reports != 1 {
		t.Errorf("报告条数 = %d，期望 1（同一人同一天唯一）", reports)
	}

	got, err := f.service.Get(context.Background(), f.user, "2026-12-07")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if got.Blocks["reflect"] != updated["reflect"] {
		t.Errorf("回读正文不一致: %q", got.Blocks["reflect"])
	}
}

func TestSubmitRejectsFutureDate(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	_, err := f.service.Submit(context.Background(), f.user, "2026-12-08", validBlocks())
	assertCode(t, err, domain.CodeDateFuture)
}

func TestBackfillClassification(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	view, err := f.service.Submit(context.Background(), f.user, "2026-12-05", validBlocks())
	if err != nil {
		t.Fatalf("补交失败: %v", err)
	}
	if view.Report.FillType != domain.FillBackfill {
		t.Errorf("fill_type = %q，期望 %q", view.Report.FillType, domain.FillBackfill)
	}
}

func TestBackfillWindow(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	_, err := f.service.Submit(context.Background(), f.user, "2026-11-20", validBlocks())
	assertCode(t, err, domain.CodeOutOfWindow)
}

func TestSubmitRequiresFields(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	blocks := validBlocks()
	blocks["content"] = "   "

	_, err := f.service.Submit(context.Background(), f.user, "2026-12-07", blocks)
	domainErr := assertCode(t, err, domain.CodeFieldRequired)
	if domainErr.Meta["field"] != "content" {
		t.Errorf("错误字段 = %q", domainErr.Meta["field"])
	}
	if domainErr.Meta["field_label"] != "学习内容" {
		t.Errorf("错误提示应带数据库里的字段标签，实际 %q", domainErr.Meta["field_label"])
	}
}

func TestFieldMaxLength(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	if _, err := f.db.Exec(`UPDATE report_fields SET max_length = 5 WHERE field_key = 'plan'`); err != nil {
		t.Fatalf("调整字段长度失败: %v", err)
	}

	blocks := validBlocks()
	blocks["plan"] = "这是一段明显超过五个字的内容"

	_, err := f.service.Submit(context.Background(), f.user, "2026-12-07", blocks)
	assertCode(t, err, domain.CodeFieldTooLong)
}

func TestInvalidDateShape(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	for _, date := range []string{"2026-13-01", "2026/12/07", "20261207", ""} {
		_, err := f.service.Submit(context.Background(), f.user, date, validBlocks())
		assertCode(t, err, domain.CodeDateInvalid)
	}
}

func TestSameDayLateClassification(t *testing.T) {
	// 截止时刻设为 09:00，当前 10:00 → 当日迟交
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)
	f.service.Deadline = mustDeadline(t, "09:00")

	view, err := f.service.Submit(context.Background(), f.user, "2026-12-07", validBlocks())
	if err != nil {
		t.Fatalf("提交失败: %v", err)
	}
	if view.Report.FillType != domain.FillSameDayLate {
		t.Errorf("fill_type = %q，期望 %q", view.Report.FillType, domain.FillSameDayLate)
	}
}

func TestGetReturnsEmptyWhenNoReport(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	view, err := f.service.Get(context.Background(), f.user, "2026-12-07")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if view.Report != nil {
		t.Errorf("不应存在报告")
	}
	if len(view.Blocks) != 0 {
		t.Errorf("正文应为空，实际 %v", view.Blocks)
	}
	if len(view.Fields) != 4 {
		t.Errorf("字段数量 = %d，期望 4", len(view.Fields))
	}
}

func mustDeadline(t *testing.T, spec string) domain.Deadline {
	t.Helper()
	deadline, err := domain.ParseDeadline(spec)
	if err != nil {
		t.Fatalf("解析截止时刻失败: %v", err)
	}
	return deadline
}

func assertCode(t *testing.T, err error, code string) *domain.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("期望错误 %s，实际没有错误", code)
	}
	domainErr, ok := domain.AsError(err)
	if !ok {
		t.Fatalf("期望领域错误 %s，实际 %T: %v", code, err, err)
	}
	if domainErr.Code != code {
		t.Fatalf("错误码 = %s，期望 %s", domainErr.Code, code)
	}
	return domainErr
}

func TestResubmitKeepsDisabledFieldContent(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	if _, err := f.service.Submit(context.Background(), f.user, "2026-12-07", validBlocks()); err != nil {
		t.Fatalf("首次提交失败: %v", err)
	}
	if _, err := f.db.Exec(`UPDATE report_fields SET status = 'disabled' WHERE field_key = 'issue'`); err != nil {
		t.Fatalf("停用字段失败: %v", err)
	}

	blocks := validBlocks()
	delete(blocks, "issue")
	if _, err := f.service.Submit(context.Background(), f.user, "2026-12-07", blocks); err != nil {
		t.Fatalf("重新提交失败: %v", err)
	}

	raw, err := os.ReadFile(f.service.Files.VersionPath(f.user.ID, "2026-12-07", 2))
	if err != nil {
		t.Fatalf("读取报告文件失败: %v", err)
	}
	if !strings.Contains(string(raw), "右肩略有不适") {
		t.Errorf("停用字段的旧正文应保留在重新提交后的文件里:\n%s", raw)
	}
}

func TestResubmitKeepsOriginalFillType(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	view, err := f.service.Submit(context.Background(), f.user, "2026-12-07", validBlocks())
	if err != nil {
		t.Fatalf("首次提交失败: %v", err)
	}
	if view.Report.FillType != domain.FillOnTime {
		t.Fatalf("首次提交应为 on_time，实际 %q", view.Report.FillType)
	}

	// 之后把截止时刻改到 09:00（当前 10:00 已过），重新提交仍应保持首次的 on_time
	f.service.Deadline = mustDeadline(t, "09:00")
	view, err = f.service.Submit(context.Background(), f.user, "2026-12-07", validBlocks())
	if err != nil {
		t.Fatalf("重新提交失败: %v", err)
	}
	if view.Report.FillType != domain.FillOnTime {
		t.Errorf("重新提交后 fill_type 应保持 on_time，实际 %q", view.Report.FillType)
	}
}

func TestDraftLifecycle(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)

	if err := f.service.SaveDraft(context.Background(), f.user, "2026-12-07", map[string]string{
		"plan": "草稿计划", "content": "草稿内容",
	}); err != nil {
		t.Fatalf("保存草稿失败: %v", err)
	}

	draft, ok, err := f.service.LoadDraft(context.Background(), f.user, "2026-12-07")
	if err != nil || !ok || draft == nil {
		t.Fatalf("读取草稿失败: ok=%v err=%v", ok, err)
	}
	if draft.Blocks["plan"] != "草稿计划" || draft.Blocks["content"] != "草稿内容" {
		t.Errorf("草稿内容回读不一致: %v", draft.Blocks)
	}
	if draft.Version != 0 {
		t.Errorf("无报告时草稿版本应为 0，实际 %d", draft.Version)
	}
	if _, ok, err := f.service.LoadDraft(context.Background(), f.user, "2026-12-06"); err != nil || ok {
		t.Errorf("草稿不应跨日期出现: ok=%v err=%v", ok, err)
	}

	if err := f.service.ClearDraft(context.Background(), f.user.ID, "2026-12-07"); err != nil {
		t.Fatalf("清理草稿失败: %v", err)
	}
	if _, ok, err := f.service.LoadDraft(context.Background(), f.user, "2026-12-07"); err != nil || ok {
		t.Errorf("清理后不应再有草稿: ok=%v err=%v", ok, err)
	}
}

func TestDraftTracksReportVersion(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)
	ctx := context.Background()

	if _, err := f.service.Submit(ctx, f.user, "2026-12-07", validBlocks()); err != nil {
		t.Fatalf("首次提交失败: %v", err)
	}
	if err := f.service.SaveDraft(ctx, f.user, "2026-12-07", map[string]string{
		"plan": "修改稿", "content": "修改稿内容",
	}); err != nil {
		t.Fatalf("保存修改草稿失败: %v", err)
	}
	draft, ok, err := f.service.LoadDraft(ctx, f.user, "2026-12-07")
	if err != nil || !ok || draft == nil {
		t.Fatalf("读取修改草稿失败: ok=%v err=%v", ok, err)
	}
	if draft.Version != 1 {
		t.Fatalf("草稿应记录基于 v1，实际 %d", draft.Version)
	}

	if _, err := f.service.Submit(ctx, f.user, "2026-12-07", validBlocks()); err != nil {
		t.Fatalf("第二次提交失败: %v", err)
	}
	// 草稿在提交后已被清理；再构造一个基于旧版本的草稿文件，验证版本号能区分。
	oldPath := f.service.Files.DraftPathForDate(f.user.ID, "2026-12-07")
	old := []byte("---\nreport_date: 2026-12-07\nversion: 1\n---\n\n## 学习计划 <!-- field:plan -->\n\n旧稿\n")
	if err := os.WriteFile(oldPath, old, 0o640); err != nil {
		t.Fatalf("写入旧草稿失败: %v", err)
	}
	stale, ok, err := f.service.LoadDraft(ctx, f.user, "2026-12-07")
	if err != nil || !ok || stale == nil {
		t.Fatalf("读取旧草稿失败: ok=%v err=%v", ok, err)
	}
	if stale.Version != 1 {
		t.Errorf("旧草稿版本 = %d，期望 1", stale.Version)
	}
}

func TestSubmitFailureKeepsOldVersionReadable(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)
	ctx := context.Background()

	if _, err := f.service.Submit(ctx, f.user, "2026-12-07", validBlocks()); err != nil {
		t.Fatalf("首次提交失败: %v", err)
	}
	if _, err := f.db.Exec(`CREATE TRIGGER fail_reports_update BEFORE UPDATE ON reports
		BEGIN SELECT RAISE(ABORT, 'forced failure'); END`); err != nil {
		t.Fatalf("创建失败触发器失败: %v", err)
	}
	updated := validBlocks()
	updated["reflect"] = "这次数据库提交应该失败"
	if _, err := f.service.Submit(ctx, f.user, "2026-12-07", updated); err == nil {
		t.Fatal("数据库提交失败时 Submit 应返回错误")
	}

	// 旧版本文件仍应可读，数据库仍指向 v1。
	view, err := f.service.Get(ctx, f.user, "2026-12-07")
	if err != nil {
		t.Fatalf("提交失败后旧报告应仍可读: %v", err)
	}
	if view.Report == nil || view.Report.Version != 1 {
		t.Fatalf("报告版本应保持 v1，实际 %+v", view.Report)
	}
	if view.Blocks["reflect"] != validBlocks()["reflect"] {
		t.Errorf("读取到了失败提交的内容: %q", view.Blocks["reflect"])
	}
	if _, err := os.Stat(f.service.Files.VersionPath(f.user.ID, "2026-12-07", 1)); err != nil {
		t.Errorf("v1 版本文件不应被删除: %v", err)
	}
}

func TestLegacyCurrentFileMigratesOnResubmit(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)
	ctx := context.Background()

	// 模拟 v0.1：数据库有 v1，正文只存在旧版 current 文件，没有 history 版本文件。
	if _, err := f.service.Submit(ctx, f.user, "2026-12-07", validBlocks()); err != nil {
		t.Fatalf("首次提交失败: %v", err)
	}
	versionPath := f.service.Files.VersionPath(f.user.ID, "2026-12-07", 1)
	legacyPath := f.service.Files.Path(f.user.ID, "2026-12-07")
	raw, err := os.ReadFile(versionPath)
	if err != nil {
		t.Fatalf("读取 v1 文件失败: %v", err)
	}
	if err := os.WriteFile(legacyPath, raw, 0o640); err != nil {
		t.Fatalf("写入旧版 current 文件失败: %v", err)
	}
	if err := os.Remove(versionPath); err != nil {
		t.Fatalf("移除版本文件失败: %v", err)
	}
	if _, err := f.service.Get(ctx, f.user, "2026-12-07"); err != nil {
		t.Fatalf("应能回退读取旧版 current 文件: %v", err)
	}
	if _, err := f.service.Submit(ctx, f.user, "2026-12-07", validBlocks()); err != nil {
		t.Fatalf("重提失败: %v", err)
	}
	if _, err := os.Stat(f.service.Files.VersionPath(f.user.ID, "2026-12-07", 1)); err != nil {
		t.Errorf("旧版 current 应迁移为 v1 版本文件: %v", err)
	}
	if _, err := os.Stat(f.service.Files.VersionPath(f.user.ID, "2026-12-07", 2)); err != nil {
		t.Errorf("新提交应写入 v2 版本文件: %v", err)
	}
}
