// Package webui 内嵌并渲染前端静态资源。
//
// 首页在服务端注入启动数据（界面文案、版本号），因此静态文件里不含任何硬编码文案；
// 即便接口暂时不可用，登录页也能拿到正确的提示文字。
package webui

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
)

//go:embed all:static
var staticFS embed.FS

const (
	staticRoot      = "static"
	bootPlaceholder = "<!--BOOT-->"
)

// Bundle 是嵌入式前端资源包。
type Bundle struct {
	assets fs.FS
	index  []byte
}

// New 加载嵌入的前端资源。
func New() (*Bundle, error) {
	assets, err := fs.Sub(staticFS, staticRoot)
	if err != nil {
		return nil, fmt.Errorf("加载前端资源失败: %w", err)
	}
	index, err := fs.ReadFile(staticFS, staticRoot+"/index.html")
	if err != nil {
		return nil, fmt.Errorf("加载首页失败: %w", err)
	}
	if !bytes.Contains(index, []byte(bootPlaceholder)) {
		return nil, fmt.Errorf("首页模板缺少 %s 占位符", bootPlaceholder)
	}
	return &Bundle{assets: assets, index: index}, nil
}

// Assets 返回静态资源根文件系统。
func (b *Bundle) Assets() fs.FS { return b.assets }

// IndexHTML 渲染首页并注入启动数据。
//
// 启动数据放在 type="application/json" 的 script 块里：浏览器不会执行它，
// 因此不触发 CSP 的 inline-script 限制，同时 json.Marshal 会转义 < > & 防止提前闭合标签。
func (b *Bundle) IndexHTML(boot any) ([]byte, error) {
	payload, err := json.Marshal(boot)
	if err != nil {
		return nil, fmt.Errorf("序列化启动数据失败: %w", err)
	}
	block := fmt.Sprintf(`<script type="application/json" id="daypost-boot">%s</script>`, payload)
	return bytes.Replace(b.index, []byte(bootPlaceholder), []byte(block), 1), nil
}
