package report

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"daypost/internal/domain"
)

// Meta 是 Markdown 前置信息（front matter）中记录的报告元数据。
type Meta struct {
	Date        string
	UserID      int64
	Username    string
	DisplayName string
	Version     int
	FillType    string
	SubmittedAt time.Time
}

// Section 是文件里的一个小节（记录标题与字段键，保持文件中的顺序）。
type Section struct {
	Key   string
	Label string
}

// Document 是解析后的 Markdown 文档。
type Document struct {
	Meta     map[string]string
	Blocks   map[string]string
	Sections []Section
}

// sectionPattern 匹配字段小节标题行。
//
// 标题中的中文标签只用于人读，解析依赖行尾的 <!-- field:key --> 标记，
// 因此字段标签可以在数据库里随意改动而不影响历史文件的解析。
var sectionPattern = regexp.MustCompile(`(?m)^## (.*?) <!-- field:([A-Za-z0-9_]+) -->[ \t]*\r?$`)

const (
	markerPrefix  = "<!-- field:"
	escapedPrefix = "<!--\u2060field:" // 在 field 前插入 word joiner（不可见、零宽）
)

// escapeContent 处理正文中可能被误认为小节标记的字符序列。
// 用户正文里几乎不可能出现 "<!-- field:"，一旦出现若不处理会破坏回读。
func escapeContent(content string) string {
	return strings.ReplaceAll(content, markerPrefix, escapedPrefix)
}

// unescapeContent 还原 escapeContent 的转义。
func unescapeContent(content string) string {
	return strings.ReplaceAll(content, escapedPrefix, markerPrefix)
}

// RenderMarkdown 把报告渲染为 Markdown 文本。
//
// 输出结构：
//
//	---
//	report_date: 2026-12-07
//	...
//	---
//
//	# 2026-12-07
//
//	## <字段标签> <!-- field:<field_key> -->
//
//	<正文>
func RenderMarkdown(meta Meta, fields []domain.Field, blocks map[string]string) []byte {
	var b strings.Builder

	b.WriteString("---\n")
	fmt.Fprintf(&b, "report_date: %s\n", meta.Date)
	fmt.Fprintf(&b, "user_id: %d\n", meta.UserID)
	fmt.Fprintf(&b, "username: %s\n", meta.Username)
	fmt.Fprintf(&b, "display_name: %s\n", strconv.Quote(meta.DisplayName))
	fmt.Fprintf(&b, "version: %d\n", meta.Version)
	fmt.Fprintf(&b, "fill_type: %s\n", meta.FillType)
	fmt.Fprintf(&b, "submitted_at: %s\n", meta.SubmittedAt.UTC().Format(time.RFC3339))
	b.WriteString("---\n\n")

	fmt.Fprintf(&b, "# %s\n\n", meta.Date)

	for _, field := range fields {
		fmt.Fprintf(&b, "## %s <!-- field:%s -->\n\n", field.Label, field.Key)
		if body := strings.TrimSpace(blocks[field.Key]); body != "" {
			b.WriteString(escapeContent(body))
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// ParseMarkdown 解析报告 Markdown，取出前置信息与各字段正文。
func ParseMarkdown(raw []byte) (*Document, error) {
	text := string(raw)

	doc := &Document{
		Meta:   map[string]string{},
		Blocks: map[string]string{},
	}

	body := text
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		if idx := strings.Index(rest, "\n---"); idx >= 0 {
			header := rest[:idx]
			body = rest[idx+len("\n---"):]
			body = strings.TrimPrefix(body, "\r")
			body = strings.TrimPrefix(body, "\n")
			for _, line := range strings.Split(header, "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				key, value, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				key = strings.TrimSpace(key)
				value = strings.TrimSpace(value)
				if strings.HasPrefix(value, `"`) {
					if unquoted, err := strconv.Unquote(value); err == nil {
						value = unquoted
					}
				}
				if key != "" {
					doc.Meta[key] = value
				}
			}
		}
	}

	matches := sectionPattern.FindAllStringSubmatchIndex(body, -1)
	for i, match := range matches {
		label := strings.TrimSpace(body[match[2]:match[3]])
		key := body[match[4]:match[5]]
		start := match[1]
		end := len(body)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		doc.Blocks[key] = unescapeContent(strings.TrimSpace(body[start:end]))
		doc.Sections = append(doc.Sections, Section{Key: key, Label: label})
	}
	return doc, nil
}
