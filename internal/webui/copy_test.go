package webui

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestStaticAssetsContainNoHardcodedCopy 守住「界面文案不硬编码」这条约定。
//
// 规则：静态资源（HTML / JS / CSS）的**非注释区域**不允许出现中文。
// 也就是说，页面上出现的每一句中文都必须来自 ui_strings 表，
// 在源码里写死「登录」「我今天的训练计划」这类文本会被这条测试拦下。
func TestStaticAssetsContainNoHardcodedCopy(t *testing.T) {
	checked := 0

	err := fs.WalkDir(staticFS, "static", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}

		ext := filepath.Ext(path)
		if ext != ".js" && ext != ".html" && ext != ".css" {
			return nil
		}

		raw, err := staticFS.ReadFile(path)
		if err != nil {
			return err
		}
		checked++

		body := stripComments(string(raw), ext)
		for index, line := range strings.Split(body, "\n") {
			if !containsCJK(line) {
				continue
			}
			t.Errorf("%s:%d 非注释内容含中文，界面文案必须来自 ui_strings 表：%q",
				path, index+1, strings.TrimSpace(line))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历静态资源失败: %v", err)
	}

	if checked == 0 {
		t.Fatal("未扫描到任何静态资源，测试未生效")
	}
}

// stripComments 去掉注释，保留其余内容。
// HTML 只处理 <!-- -->；JS / CSS 处理 // 与 /* */。
func stripComments(source, ext string) string {
	var out strings.Builder
	i, n := 0, len(source)

	for i < n {
		if ext == ".html" && strings.HasPrefix(source[i:], "<!--") {
			end := strings.Index(source[i:], "-->")
			if end < 0 {
				break
			}
			i += end + 3
			continue
		}

		if ext != ".html" && strings.HasPrefix(source[i:], "/*") {
			end := strings.Index(source[i:], "*/")
			if end < 0 {
				break
			}
			i += end + 2
			continue
		}

		if ext != ".html" && strings.HasPrefix(source[i:], "//") {
			// 保留换行，便于报错时行号正确
			end := strings.IndexByte(source[i:], '\n')
			if end < 0 {
				break
			}
			out.WriteString("\n")
			i += end + 1
			continue
		}

		out.WriteByte(source[i])
		i++
	}
	return out.String()
}

// containsCJK 判断是否含中日韩字符或全角标点。
func containsCJK(line string) bool {
	for _, r := range line {
		switch {
		case r >= 0x4E00 && r <= 0x9FFF: // 汉字
			return true
		case r >= 0x3000 && r <= 0x303F: // 中文标点
			return true
		case r >= 0xFF00 && r <= 0xFFEF: // 全角字符
			return true
		}
	}
	return false
}
