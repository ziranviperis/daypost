package report_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"testing"
	"time"

	"daypost/internal/domain"
	"daypost/internal/report"
)

func testAttachmentPNG(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatalf("解码测试图片失败: %v", err)
	}
	return data
}

func TestDraftAndSubmittedAttachmentsSurviveCleanup(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)
	ctx := context.Background()
	svc, err := report.NewAttachmentService(f.store, f.dataDir)
	if err != nil {
		t.Fatalf("创建附件服务失败: %v", err)
	}
	att, err := svc.Save(ctx, f.user.ID, "shot.png", testAttachmentPNG(t))
	if err != nil {
		t.Fatalf("上传附件失败: %v", err)
	}
	ref := fmt.Sprintf("![截图](/a/%d)", att.ID)
	if err := f.service.SaveDraft(ctx, f.user, "2026-12-07", map[string]string{
		"plan": "计划", "content": ref,
	}); err != nil {
		t.Fatalf("保存带图草稿失败: %v", err)
	}

	// 即使超过清理窗口，草稿引用的附件也不应被当作孤儿删除。
	if _, err := svc.CleanupOrphans(ctx, now.Add(48*time.Hour)); err != nil {
		t.Fatalf("清理孤儿附件失败: %v", err)
	}
	if got, err := f.store.AttachmentByID(ctx, att.ID); err != nil || got == nil {
		t.Fatalf("草稿引用的附件被误删: %v", err)
	}

	blocks := validBlocks()
	blocks["content"] = blocks["content"] + "\n\n" + ref
	if _, err := f.service.Submit(ctx, f.user, "2026-12-07", blocks); err != nil {
		t.Fatalf("提交带图报告失败: %v", err)
	}
	if _, err := svc.CleanupOrphans(ctx, now.Add(96*time.Hour)); err != nil {
		t.Fatalf("提交后清理孤儿附件失败: %v", err)
	}
	got, err := f.store.AttachmentByID(ctx, att.ID)
	if err != nil || got == nil {
		t.Fatalf("正式报告引用的附件被误删: %v", err)
	}
	if got.ReportID == nil {
		t.Fatal("提交后附件应绑定到报告")
	}
}

func TestMigrateLegacyDraftProtectsAttachment(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)
	ctx := context.Background()
	svc, err := report.NewAttachmentService(f.store, f.dataDir)
	if err != nil {
		t.Fatalf("创建附件服务失败: %v", err)
	}
	att, err := svc.Save(ctx, f.user.ID, "shot.png", testAttachmentPNG(t))
	if err != nil {
		t.Fatalf("上传附件失败: %v", err)
	}
	legacy := fmt.Sprintf("---\nreport_date: 2026-12-07\nversion: 0\n---\n\n## 学习计划 <!-- field:plan -->\n\n![图](/a/%d)\n", att.ID)
	if err := os.WriteFile(f.service.Files.DraftPath(f.user.ID), []byte(legacy), 0o640); err != nil {
		t.Fatalf("写入旧版草稿失败: %v", err)
	}
	if err := f.service.MigrateLegacyDrafts(ctx); err != nil {
		t.Fatalf("迁移旧版草稿失败: %v", err)
	}
	if _, err := os.Stat(f.service.Files.DraftPathForDate(f.user.ID, "2026-12-07")); err != nil {
		t.Fatalf("新格式草稿不存在: %v", err)
	}
	if _, err := os.Stat(f.service.Files.DraftPath(f.user.ID)); !os.IsNotExist(err) {
		t.Fatalf("旧版草稿应已移除: %v", err)
	}
	if _, err := svc.CleanupOrphans(ctx, now.Add(48*time.Hour)); err != nil {
		t.Fatalf("清理孤儿附件失败: %v", err)
	}
	if got, err := f.store.AttachmentByID(ctx, att.ID); err != nil || got == nil {
		t.Fatalf("迁移后草稿附件不应被清理: %v", err)
	}
}

func TestAttachmentUserQuota(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, shanghai)
	f := newFixture(t, now)
	ctx := context.Background()
	svc, err := report.NewAttachmentService(f.store, f.dataDir)
	if err != nil {
		t.Fatalf("创建附件服务失败: %v", err)
	}
	data := testAttachmentPNG(t)
	svc.MaxUserBytes = int64(len(data)) + 10
	if _, err := svc.Save(ctx, f.user.ID, "one.png", data); err != nil {
		t.Fatalf("配额内上传应成功: %v", err)
	}
	if _, err := svc.Save(ctx, f.user.ID, "two.png", data); err == nil {
		t.Fatal("超过用户配额的上传应被拒绝")
	} else if de, ok := domain.AsError(err); !ok || de.Code != domain.CodeUploadTooLarge {
		t.Fatalf("应返回 UPLOAD_TOO_LARGE，实际 %v", err)
	}
}
