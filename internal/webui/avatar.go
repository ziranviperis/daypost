package webui

import (
	"fmt"
	"html/template"
	"strings"
)

// AvatarSVG 由用户名确定性地生成一个 5×5 对称图案头像。
//
// 不存文件、不请求图片：同一个用户名永远得到同一个图案与色调。
func AvatarSVG(username string) template.HTML {
	h := fnv32a(username)
	if h == 0 {
		h = 1
	}
	next := func() uint32 {
		h ^= h << 13
		h ^= h >> 17
		h ^= h << 5
		return h
	}

	hues := []int{217, 173, 142, 28, 262, 337}
	hue := hues[fnv32a(username+"#")%uint32(len(hues))]
	fg := fmt.Sprintf("hsl(%d 52%% 44%%)", hue)
	bg := fmt.Sprintf("hsl(%d 58%% 92%%)", hue)

	type cell struct{ x, y int }
	var cells []cell
	for y := 0; y < 5; y++ {
		for x := 0; x < 3; x++ {
			if next()%2 == 1 {
				cells = append(cells, cell{x, y})
				if x < 2 {
					cells = append(cells, cell{4 - x, y})
				}
			}
		}
	}
	if len(cells) < 5 {
		cells = append(cells, cell{2, 2}, cell{1, 1}, cell{3, 3})
	}

	var b strings.Builder
	b.WriteString(`<svg viewBox="0 0 5 5" shape-rendering="crispEdges" aria-hidden="true">`)
	fmt.Fprintf(&b, `<rect width="5" height="5" fill="%s"/>`, bg)
	for _, c := range cells {
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="1" height="1" fill="%s"/>`, c.x, c.y, fg)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

func fnv32a(s string) uint32 {
	var h uint32 = 2166136261
	for _, r := range s {
		h ^= uint32(r)
		h *= 16777619
	}
	return h
}
