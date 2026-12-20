package tmind

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// 最小可用的 .docx 导入/导出：只处理纯文本、标题样式与列表符号；
// 明确不支持：批注、修订、页眉页脚、图表、图片、域代码、宏、复杂表格合并。
const DocxLimitation = "最小实现：支持段落与标题样式（Heading1-3）的导入/导出；不支持批注、修订、图表、图片、域代码、合并单元格与宏。"

func xmlEsc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// ExportDocx 把 Markdown 风格文本转成最小 .docx（WordprocessingML）。
func ExportDocx(md string) ([]byte, error) {
	if len(md) > MaxDocBytes {
		return nil, errors.New("文档过长，无法导出 docx")
	}
	var body strings.Builder
	flushPara := func(text, style string) {
		if strings.TrimSpace(text) == "" {
			body.WriteString("<w:p/>")
			return
		}
		body.WriteString("<w:p>")
		if style != "" {
			body.WriteString(`<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`)
		}
		for i, line := range strings.Split(text, "\n") {
			if i > 0 {
				body.WriteString("<w:r><w:br/></w:r>")
			}
			body.WriteString(`<w:r><w:t xml:space="preserve">` + xmlEsc(line) + `</w:t></w:r>`)
		}
		body.WriteString("</w:p>")
	}
	inCode := false
	for _, raw := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, " \t")
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			flushPara(line, "")
			continue
		}
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trim, "### "):
			flushPara(strings.TrimPrefix(trim, "### "), "Heading3")
		case strings.HasPrefix(trim, "## "):
			flushPara(strings.TrimPrefix(trim, "## "), "Heading2")
		case strings.HasPrefix(trim, "# "):
			flushPara(strings.TrimPrefix(trim, "# "), "Heading1")
		case strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* "):
			flushPara(trim[2:], "ListParagraph")
		case strings.HasPrefix(trim, "> "):
			flushPara(strings.TrimPrefix(trim, "> "), "Quote")
		default:
			flushPara(strings.ReplaceAll(strings.Trim(trim, "|"), "|", "  |  "), "")
		}
	}
	doc := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		body.String() + `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr></w:body></w:document>`
	ct := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`
	rels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, content)
		return err
	}
	if err := add("[Content_Types].xml", ct); err != nil {
		return nil, err
	}
	if err := add("_rels/.rels", rels); err != nil {
		return nil, err
	}
	if err := add("word/document.xml", doc); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ImportDocx 从 .docx 中提取标题与段落文本为 Markdown 风格文本。
func ImportDocx(data []byte) (string, error) {
	if len(data) > MaxFileBytes {
		return "", errors.New("docx 文件超过大小上限")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", errors.New("不是合法的 docx（ZIP）文件")
	}
	if len(zr.File) > MaxEntries {
		return "", errors.New("docx 条目数异常")
	}
	var docFile *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return "", errors.New("docx 缺少 word/document.xml")
	}
	rc, err := docFile.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	dec := xml.NewDecoder(io.LimitReader(rc, MaxFileBytes+1))
	var out strings.Builder
	var curStyle string
	var pending []string
	closePara := func() {
		text := strings.Join(pending, "")
		pending = nil
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			return
		}
		st := strings.ToLower(curStyle)
		curStyle = ""
		switch st {
		case "heading1", "title":
			out.WriteString("# " + trimmed + "\n\n")
		case "heading2":
			out.WriteString("## " + trimmed + "\n\n")
		case "heading3", "heading4":
			out.WriteString("### " + trimmed + "\n\n")
		case "listparagraph":
			out.WriteString("- " + trimmed + "\n")
		case "quote", "intensequote":
			out.WriteString("> " + trimmed + "\n\n")
		default:
			out.WriteString(trimmed + "\n\n")
		}
	}
	inPara := false
	inText := false
	total := 0
	for {
		tok, terr := dec.Token()
		if terr == io.EOF {
			break
		}
		if terr != nil {
			return out.String(), fmt.Errorf("解析 document.xml 中断: %v", terr)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				inPara = true
				pending = nil
				curStyle = ""
			case "pStyle":
				for _, a := range t.Attr {
					if a.Name.Local == "val" {
						curStyle = a.Value
					}
				}
			case "t":
				inText = true
			case "br", "tab":
				if inPara {
					pending = append(pending, "\n")
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if inPara {
					closePara()
				}
				inPara = false
			}
		case xml.CharData:
			if inPara && inText {
				s := string(t)
				total += len(s)
				if total > MaxDocBytes {
					return "", errors.New("docx 文本超过上限")
				}
				pending = append(pending, s)
			}
		}
	}
	res := strings.TrimRight(out.String(), "\n") + "\n"
	return res, nil
}
