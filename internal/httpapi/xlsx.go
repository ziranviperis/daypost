package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// 这里实现一个只依赖标准库的最小 xlsx 读写器：
// 读取用于学生账号批量导入（共享字符串 / 内联字符串 / 普通数字文本），
// 写入用于生成导入模板。

type xlSharedStrings struct {
	Items []xlSharedString `xml:"si"`
}

type xlSharedString struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (s xlSharedString) plain() string {
	if len(s.Runs) == 0 {
		return s.Text
	}
	var b strings.Builder
	b.WriteString(s.Text)
	for _, r := range s.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

type xlWorksheet struct {
	Rows []struct {
		Cells []struct {
			Ref  string         `xml:"r,attr"`
			Type string         `xml:"t,attr"`
			V    string         `xml:"v"`
			IS   xlSharedString `xml:"is"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

func readZipFile(files map[string]*zip.File, name string) ([]byte, error) {
	f, ok := files[name]
	if !ok {
		return nil, fmt.Errorf("缺少 %s", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, 10<<20))
}

// columnIndex 把单元格引用（如 A1、BC12）的列字母转换成 0 开始的列号。
func columnIndex(ref string) int {
	col := 0
	for _, r := range ref {
		if r == '$' {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			col = col*26 + int(r-'A'+1)
		} else if r >= 'a' && r <= 'z' {
			col = col*26 + int(r-'a'+1)
		} else {
			break
		}
	}
	if col == 0 {
		return 0
	}
	return col - 1
}

func columnName(index int) string {
	// 0 -> A, 25 -> Z, 26 -> AA
	name := ""
	index++
	for index > 0 {
		index--
		name = string(rune('A'+index%26)) + name
		index /= 26
	}
	return name
}

// parseXLSXRows 读取第一个工作表，返回按行列展开的文本内容。
func parseXLSXRows(data []byte) ([][]string, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("无法读取 Excel 文件（需要 .xlsx 格式）")
	}
	files := make(map[string]*zip.File, len(reader.File))
	for _, f := range reader.File {
		files[f.Name] = f
	}

	var shared []string
	if raw, err := readZipFile(files, "xl/sharedStrings.xml"); err == nil {
		var sst xlSharedStrings
		if err := xml.Unmarshal(raw, &sst); err != nil {
			return nil, fmt.Errorf("解析 Excel 共享字符串失败")
		}
		shared = make([]string, len(sst.Items))
		for i, item := range sst.Items {
			shared[i] = item.plain()
		}
	}

	sheetName := "xl/worksheets/sheet1.xml"
	if _, ok := files[sheetName]; !ok {
		var candidates []string
		for name := range files {
			if strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml") {
				candidates = append(candidates, name)
			}
		}
		sort.Strings(candidates)
		if len(candidates) == 0 {
			return nil, fmt.Errorf("Excel 文件里没有找到工作表")
		}
		sheetName = candidates[0]
	}
	raw, err := readZipFile(files, sheetName)
	if err != nil {
		return nil, fmt.Errorf("读取 Excel 工作表失败")
	}
	var sheet xlWorksheet
	if err := xml.Unmarshal(raw, &sheet); err != nil {
		return nil, fmt.Errorf("解析 Excel 工作表失败")
	}

	rows := make([][]string, 0, len(sheet.Rows))
	for _, row := range sheet.Rows {
		if len(rows) >= 5000 {
			return nil, fmt.Errorf("Excel 行数过多（最多 5000 行）")
		}
		values := []string{}
		nextCol := 0
		for _, cell := range row.Cells {
			col := nextCol
			if cell.Ref != "" {
				col = columnIndex(cell.Ref)
			}
			for len(values) <= col {
				values = append(values, "")
			}
			value := ""
			switch cell.Type {
			case "s":
				if idx, err := strconv.Atoi(strings.TrimSpace(cell.V)); err == nil && idx >= 0 && idx < len(shared) {
					value = shared[idx]
				}
			case "inlineStr":
				value = cell.IS.plain()
			default:
				value = cell.V
			}
			values[col] = strings.TrimSpace(value)
			nextCol = col + 1
		}
		rows = append(rows, values)
	}
	return rows, nil
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// buildStudentImportTemplate 生成一份只带表头的学生导入模板 xlsx。
func buildStudentImportTemplate() ([]byte, error) {
	headers := []string{"用户名", "姓名", "初始密码", "组别"}
	var row strings.Builder
	row.WriteString(`<row r="1">`)
	for i, h := range headers {
		ref := fmt.Sprintf("%s1", columnName(i))
		row.WriteString(`<c r="` + ref + `" t="inlineStr"><is><t>` + xmlEscape(h) + `</t></is></c>`)
	}
	row.WriteString(`</row>`)
	sheet := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
		row.String() + `</sheetData></worksheet>`

	files := []struct {
		name string
		body string
	}{
		{
			"[Content_Types].xml",
			`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
				`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
				`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
				`<Default Extension="xml" ContentType="application/xml"/>` +
				`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
				`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
				`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
				`</Types>`,
		},
		{
			"_rels/.rels",
			`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
				`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
				`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
				`</Relationships>`,
		},
		{
			"xl/workbook.xml",
			`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
				`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
				`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
				`<sheets><sheet name="学生导入" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		},
		{
			"xl/_rels/workbook.xml.rels",
			`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
				`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
				`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
				`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>` +
				`</Relationships>`,
		},
		{
			"xl/styles.xml",
			`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
				`<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
				`<fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts>` +
				`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
				`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
				`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
				`<cellXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/></cellXfs>` +
				`</styleSheet>`,
		},
		{"xl/worksheets/sheet1.xml", sheet},
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(f.body)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
