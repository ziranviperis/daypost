// Package webui 内嵌并渲染服务端页面模板与静态资源。
package webui

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"io/fs"
)

//go:embed templates/*.html static
var files embed.FS

// Bundle 是嵌入式前端资源包。
type Bundle struct {
	pages  map[string]*template.Template
	assets fs.FS
}

// 每个页面模板文件定义 "content"，由 layout.html 的 "layout" 包起来。
var pageNames = []string{"login", "home", "report", "error", "groups", "groupedit", "members", "settings", "reportview"}

// New 加载嵌入的模板与静态资源。
func New() (*Bundle, error) {
	layout, err := files.ReadFile("templates/layout.html")
	if err != nil {
		return nil, fmt.Errorf("读取布局模板失败: %w", err)
	}
	base, err := template.New("layout").Funcs(template.FuncMap{}).Parse(string(layout))
	if err != nil {
		return nil, fmt.Errorf("解析布局模板失败: %w", err)
	}
	partials, err := files.ReadFile("templates/group_editor.html")
	if err != nil {
		return nil, fmt.Errorf("读取公共模板失败: %w", err)
	}
	if _, err := base.Parse(string(partials)); err != nil {
		return nil, fmt.Errorf("解析公共模板失败: %w", err)
	}

	bundle := &Bundle{pages: map[string]*template.Template{}}
	for _, name := range pageNames {
		raw, err := files.ReadFile("templates/" + name + ".html")
		if err != nil {
			return nil, fmt.Errorf("读取页面模板 %s 失败: %w", name, err)
		}
		clone, err := base.Clone()
		if err != nil {
			return nil, fmt.Errorf("复制布局模板失败: %w", err)
		}
		if _, err := clone.Parse(string(raw)); err != nil {
			return nil, fmt.Errorf("解析页面模板 %s 失败: %w", name, err)
		}
		bundle.pages[name] = clone
	}

	assets, err := fs.Sub(files, "static")
	if err != nil {
		return nil, fmt.Errorf("加载静态资源失败: %w", err)
	}
	bundle.assets = assets
	return bundle, nil
}

// Render 渲染指定页面到 w。
func (b *Bundle) Render(w io.Writer, page string, data any) error {
	tpl, ok := b.pages[page]
	if !ok {
		return fmt.Errorf("未知页面模板 %q", page)
	}
	return tpl.ExecuteTemplate(w, "layout", data)
}

// Assets 返回静态资源根文件系统。
func (b *Bundle) Assets() fs.FS { return b.assets }
