package report

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

// RenderHTML 把编辑器产出的 Markdown 渲染成安全的 HTML。
//
// 只支持编辑器会产生的子集：段落、标题、列表、引用、代码块、加粗/斜体/行内代码、
// 链接、图片。原文先做 HTML 转义，因此不会透传任何原始 HTML。
func RenderHTML(src string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var out strings.Builder

	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if trimmed == "" {
			i++
			continue
		}

		// 代码块
		if strings.HasPrefix(trimmed, "```") {
			j := i + 1
			var buf []string
			for j < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[j]), "```") {
				buf = append(buf, lines[j])
				j++
			}
			out.WriteString("<pre><code>")
			out.WriteString(html.EscapeString(strings.Join(buf, "\n")))
			out.WriteString("</code></pre>\n")
			if j < len(lines) {
				j++
			}
			i = j
			continue
		}

		// 标题
		if m := headingRe.FindStringSubmatch(trimmed); m != nil {
			level := len(m[1])
			if level > 3 {
				level = 3
			}
			fmt.Fprintf(&out, "<h%d>%s</h%d>\n", level, inline(m[2]), level)
			i++
			continue
		}

		// 引用
		if strings.HasPrefix(trimmed, ">") {
			var buf []string
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if !strings.HasPrefix(t, ">") {
					break
				}
				buf = append(buf, strings.TrimSpace(strings.TrimPrefix(t, ">")))
				i++
			}
			parts := make([]string, len(buf))
			for idx, b := range buf {
				parts[idx] = inline(b)
			}
			out.WriteString("<blockquote><p>" + strings.Join(parts, "<br>") + "</p></blockquote>\n")
			continue
		}

		// 无序列表
		if ulRe.MatchString(trimmed) {
			out.WriteString("<ul>")
			for i < len(lines) {
				m := ulRe.FindStringSubmatch(strings.TrimSpace(lines[i]))
				if m == nil {
					break
				}
				out.WriteString("<li>" + inline(m[1]) + "</li>")
				i++
			}
			out.WriteString("</ul>\n")
			continue
		}

		// 有序列表
		if olRe.MatchString(trimmed) {
			out.WriteString("<ol>")
			for i < len(lines) {
				m := olRe.FindStringSubmatch(strings.TrimSpace(lines[i]))
				if m == nil {
					break
				}
				out.WriteString("<li>" + inline(m[2]) + "</li>")
				i++
			}
			out.WriteString("</ol>\n")
			continue
		}

		// 独占一行的图片
		if imageOnlyRe.MatchString(trimmed) {
			out.WriteString(inline(trimmed) + "\n")
			i++
			continue
		}

		// 段落
		var para []string
		for i < len(lines) {
			t := strings.TrimSpace(lines[i])
			if t == "" || strings.HasPrefix(t, "```") || headingRe.MatchString(t) ||
				strings.HasPrefix(t, ">") || ulRe.MatchString(t) || olRe.MatchString(t) || imageOnlyRe.MatchString(t) {
				break
			}
			para = append(para, t)
			i++
		}
		if len(para) > 0 {
			out.WriteString("<p>" + inline(strings.Join(para, " ")) + "</p>\n")
		}
	}
	return out.String()
}

var (
	headingRe   = regexp.MustCompile(`^(#{1,3})\s+(.*)$`)
	ulRe        = regexp.MustCompile(`^[-*]\s+(.*)$`)
	olRe        = regexp.MustCompile(`^\d+\.\s+(.*)$`)
	imageOnlyRe = regexp.MustCompile(`^!\[[^\]]*\]\([^)\s]+\)$`)

	codeRe   = regexp.MustCompile("`([^`]+)`")
	imgRe    = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)\)`)
	linkRe   = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	boldRe   = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	italicRe = regexp.MustCompile(`\*([^*\n]+)\*`)
	strikeRe = regexp.MustCompile(`~~([^~\n]+)~~`)
)

// inline 处理行内语法；输入先做 HTML 转义，保证不会注入标签。
func inline(src string) string {
	text := html.EscapeString(src)

	// 行内代码先抽出来，避免内部再被当作粗体/斜体处理
	var codes []string
	text = codeRe.ReplaceAllStringFunc(text, func(m string) string {
		inner := codeRe.FindStringSubmatch(m)[1]
		codes = append(codes, inner)
		return fmt.Sprintf("\x00%d\x00", len(codes)-1)
	})

	text = imgRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := imgRe.FindStringSubmatch(m)
		return `<img src="` + safeURL(sub[2]) + `" alt="` + sub[1] + `">`
	})
	text = linkRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := linkRe.FindStringSubmatch(m)
		return `<a href="` + safeURL(sub[2]) + `" target="_blank" rel="noopener noreferrer">` + sub[1] + `</a>`
	})
	text = boldRe.ReplaceAllString(text, "<strong>$1</strong>")
	text = italicRe.ReplaceAllString(text, "<em>$1</em>")
	text = strikeRe.ReplaceAllString(text, "<del>$1</del>")

	for i, code := range codes {
		text = strings.ReplaceAll(text, fmt.Sprintf("\x00%d\x00", i), "<code>"+code+"</code>")
	}
	return text
}

// safeURL 只放行相对路径（站内图片）与 http(s) 链接。
func safeURL(u string) string {
	lower := strings.ToLower(strings.TrimSpace(u))
	switch {
	case strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//"):
		return u
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		return u
	default:
		return "#"
	}
}
