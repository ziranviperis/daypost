package report_test

import (
	"strings"
	"testing"
	"time"

	"daypost/internal/domain"
	"daypost/internal/report"
)

func testFields() []domain.Field {
	return []domain.Field{
		{Key: "training_plan", Label: "我今天的训练计划", Required: true, MaxLength: 4000, SortOrder: 10},
		{Key: "training_content", Label: "我今天的训练内容", Required: true, MaxLength: 4000, SortOrder: 20},
	}
}

func TestRenderAndParseRoundTrip(t *testing.T) {
	submittedAt := time.Date(2026, 12, 7, 2, 3, 4, 0, time.UTC)
	meta := report.Meta{
		Date:        "2026-12-07",
		UserID:      7,
		Username:    "zhangsan",
		DisplayName: `张三 "三"`,
		Version:     3,
		FillType:    domain.FillBackfill,
		SubmittedAt: submittedAt,
	}
	blocks := map[string]string{
		"training_plan":    "卧推 4×8 @ 70kg\n\n## 这不是小节标题 <!-- field:not_a_field -->\n引体向上 3×10",
		"training_content": "完成全部动作，最后一组力竭。",
	}

	raw := report.RenderMarkdown(meta, testFields(), blocks)

	if !strings.HasPrefix(string(raw), "---\n") {
		t.Fatalf("Markdown 缺少前置信息: %q", string(raw))
	}
	if !strings.Contains(string(raw), "## 我今天的训练计划 <!-- field:training_plan -->") {
		t.Fatalf("Markdown 缺少字段小节标题:\n%s", string(raw))
	}

	doc, err := report.ParseMarkdown(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}

	if got := doc.Meta["report_date"]; got != meta.Date {
		t.Errorf("report_date = %q，期望 %q", got, meta.Date)
	}
	if got := doc.Meta["display_name"]; got != meta.DisplayName {
		t.Errorf("display_name = %q，期望 %q", got, meta.DisplayName)
	}
	if got := doc.Meta["version"]; got != "3" {
		t.Errorf("version = %q，期望 3", got)
	}
	if got := doc.Meta["fill_type"]; got != domain.FillBackfill {
		t.Errorf("fill_type = %q，期望 %q", got, domain.FillBackfill)
	}

	for key, want := range blocks {
		if got := doc.Blocks[key]; got != want {
			t.Errorf("字段 %s 回读不一致:\n got: %q\nwant: %q", key, got, want)
		}
	}

	if _, ok := doc.Blocks["not_a_field"]; ok {
		t.Error("正文中的伪标记不应被解析为字段")
	}
}

func TestParseWithoutFrontMatter(t *testing.T) {
	raw := "## 我今天的训练计划 <!-- field:training_plan -->\n\n随便写点\n"
	doc, err := report.ParseMarkdown([]byte(raw))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if doc.Blocks["training_plan"] != "随便写点" {
		t.Errorf("training_plan = %q", doc.Blocks["training_plan"])
	}
	if len(doc.Meta) != 0 {
		t.Errorf("不应解析出前置信息，得到 %v", doc.Meta)
	}
}

func TestLabelChangeKeepsOldFilesReadable(t *testing.T) {
	raw := report.RenderMarkdown(
		report.Meta{Date: "2026-12-07", Version: 1, FillType: domain.FillOnTime, SubmittedAt: time.Now()},
		testFields(),
		map[string]string{"training_plan": "内容 A"},
	)

	renamed := testFields()
	renamed[0].Label = "改过的标签"

	doc, err := report.ParseMarkdown(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if doc.Blocks["training_plan"] != "内容 A" {
		t.Errorf("标签改名后仍应按 field_key 读到正文，实际 %q", doc.Blocks["training_plan"])
	}
	_ = renamed
}
