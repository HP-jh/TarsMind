package tmind

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"
)

// 容器内固定条目名。.tmind 是基于 ZIP（archive/zip）的单文件容器。
const (
	EntryManifest = "manifest.json"
	EntryDoc      = "document.md"
	EntryMindmap  = "mindmap.json"
	EntryTimeline = "timeline.json"
	EntryRuns     = "runs.jsonl"
	EntryDocx     = "word.docx"
	EntryAttach   = "attachments/"
)

type Info struct {
	Format      string   `json:"format"`
	FormatVer   int      `json:"formatVersion"`
	AppVersion  string   `json:"appVersion"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Positioning string   `json:"positioning"`
	Nodes       int      `json:"nodes"`
	Layers      int      `json:"layers"`
	Events      int      `json:"events"`
	Runs        int      `json:"runs"`
	DocBytes    int      `json:"docBytes"`
	Attachments int      `json:"attachments"`
	HasDocx     bool     `json:"hasDocx"`
	Files       []string `json:"files"`
}

// Pack 把 Container 写成 .tmind（ZIP）字节流。
func Pack(c *Container) ([]byte, error) {
	if c == nil {
		return nil, errors.New("容器为空")
	}
	if err := Validate(c); err != nil {
		return nil, err
	}
	now := Now()
	c.Manifest.Format = FormatName
	c.Manifest.FormatVersion = FormatVersion
	if c.Manifest.AppVersion == "" {
		c.Manifest.AppVersion = Version
	}
	if c.Manifest.CreatedAt == "" {
		c.Manifest.CreatedAt = now
	}
	c.Manifest.UpdatedAt = now
	c.Manifest.ID = c.Mindmap.ID
	c.Manifest.Name = c.Mindmap.Name
	c.Manifest.Positioning = c.Mindmap.Positioning
	c.Manifest.DocVersion = c.DocVersion
	c.Manifest.MindmapVersion = c.Mindmap.Version
	c.Mindmap.UpdatedAt = now

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte, method uint16) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: time.Now()})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	nowT := time.Now()
	_ = nowT
	// 先占位 manifest，最后回填文件清单。
	files := []string{EntryDoc, EntryMindmap, EntryTimeline, EntryRuns}
	if len(c.Docx) > 0 {
		files = append(files, EntryDocx)
	}
	attKeys := make([]string, 0, len(c.Attachments))
	for k := range c.Attachments {
		attKeys = append(attKeys, k)
	}
	sort.Strings(attKeys)
	for _, k := range attKeys {
		files = append(files, EntryAttach+cleanAttachName(k))
	}
	c.Manifest.Files = files
	manifest, err := json.MarshalIndent(c.Manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := add(EntryManifest, manifest, zip.Deflate); err != nil {
		return nil, err
	}
	if err := add(EntryDoc, []byte(c.Doc), zip.Deflate); err != nil {
		return nil, err
	}
	mm, err := json.MarshalIndent(c.Mindmap, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := add(EntryMindmap, mm, zip.Deflate); err != nil {
		return nil, err
	}
	tl := c.Timeline
	tl.Version = c.TimelineVersion
	tlb, err := json.MarshalIndent(tl, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := add(EntryTimeline, tlb, zip.Deflate); err != nil {
		return nil, err
	}
	var runs bytes.Buffer
	for _, r := range c.Runs {
		b, _ := json.Marshal(r)
		runs.Write(b)
		runs.WriteByte('\n')
	}
	if err := add(EntryRuns, runs.Bytes(), zip.Deflate); err != nil {
		return nil, err
	}
	if len(c.Docx) > 0 {
		if err := add(EntryDocx, c.Docx, zip.Deflate); err != nil {
			return nil, err
		}
	}
	for _, k := range attKeys {
		// 附件不压缩：避免被当作压缩炸弹载体，也便于流式读取。
		if err := add(EntryAttach+cleanAttachName(k), c.Attachments[k], zip.Store); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func cleanAttachName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Clean("/" + name)
	name = strings.TrimPrefix(name, "/")
	if name == "" || name == "." {
		name = "unnamed"
	}
	return name
}

var (
	ErrZipSlip   = errors.New("容器包含非法路径（路径穿越）")
	ErrBomb      = errors.New("容器条目过大或压缩比异常（疑似压缩炸弹）")
	ErrBadFormat = errors.New("不是合法的 TarsMind 容器")
)

func safeEntryName(name string) error {
	if name == "" || strings.ContainsRune(name, 0) || strings.Contains(name, "\\") {
		return ErrZipSlip
	}
	if strings.HasPrefix(name, "/") || (len(name) > 1 && name[1] == ':') {
		return ErrZipSlip
	}
	cleaned := path.Clean(name)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || cleaned != strings.TrimSuffix(name, "/") && !strings.HasSuffix(name, "/") {
		if cleaned != name && !strings.HasSuffix(name, "/") {
			return ErrZipSlip
		}
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == ".." {
			return ErrZipSlip
		}
	}
	return nil
}

// Unpack 从 .tmind 字节流读取并校验内容。限制条目数、单条与总解压体积、压缩比。
func Unpack(data []byte) (*Container, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadFormat, err)
	}
	if len(zr.File) == 0 || len(zr.File) > MaxEntries {
		return nil, fmt.Errorf("%w: 条目数非法(%d)", ErrBadFormat, len(zr.File))
	}
	readEntry := func(f *zip.File) ([]byte, error) {
		if err := safeEntryName(f.Name); err != nil {
			return nil, err
		}
		limit := int64(MaxFileBytes)
		if f.Name == EntryManifest || f.Name == EntryMindmap || f.Name == EntryTimeline || f.Name == EntryRuns {
			limit = 8 << 20
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > limit {
			return nil, fmt.Errorf("%w: %s 超过单条上限", ErrBomb, f.Name)
		}
		// 压缩炸弹启发式：高压缩比且解压后较大。
		if f.Method == zip.Deflate && len(b) > 512<<10 && f.CompressedSize64 > 0 && uint64(len(b)) > 100*f.CompressedSize64 {
			return nil, fmt.Errorf("%w: %s 压缩比异常", ErrBomb, f.Name)
		}
		return b, nil
	}
	c := &Container{Attachments: map[string][]byte{}}
	var total int64
	var haveManifest bool
	for _, f := range zr.File {
		if err := safeEntryName(f.Name); err != nil {
			return nil, err
		}
		total += int64(f.UncompressedSize64)
		if total > MaxUnpackBytes {
			return nil, fmt.Errorf("%w: 解压总量超过上限", ErrBomb)
		}
		switch {
		case f.Name == EntryManifest:
			b, err := readEntry(f)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(b, &c.Manifest); err != nil {
				return nil, fmt.Errorf("%w: manifest 非法: %v", ErrBadFormat, err)
			}
			haveManifest = true
		case f.Name == EntryDoc:
			b, err := readEntry(f)
			if err != nil {
				return nil, err
			}
			if len(b) > MaxDocBytes {
				return nil, fmt.Errorf("%w: 文档正文超过 %d 字节", ErrBomb, MaxDocBytes)
			}
			c.Doc = string(b)
		case f.Name == EntryMindmap:
			b, err := readEntry(f)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(b, &c.Mindmap); err != nil {
				return nil, fmt.Errorf("%w: mindmap.json 非法: %v", ErrBadFormat, err)
			}
		case f.Name == EntryTimeline:
			b, err := readEntry(f)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(b, &c.Timeline); err != nil {
				return nil, fmt.Errorf("%w: timeline.json 非法: %v", ErrBadFormat, err)
			}
		case f.Name == EntryRuns:
			b, err := readEntry(f)
			if err != nil {
				return nil, err
			}
			for _, ln := range strings.Split(string(b), "\n") {
				ln = strings.TrimSpace(ln)
				if ln == "" {
					continue
				}
				var r RunRecord
				if err := json.Unmarshal([]byte(ln), &r); err != nil {
					return nil, fmt.Errorf("%w: runs.jsonl 含非法行", ErrBadFormat)
				}
				c.Runs = append(c.Runs, r)
			}
		case f.Name == EntryDocx:
			b, err := readEntry(f)
			if err != nil {
				return nil, err
			}
			c.Docx = b
		case strings.HasPrefix(f.Name, EntryAttach):
			b, err := readEntry(f)
			if err != nil {
				return nil, err
			}
			c.Attachments[strings.TrimPrefix(f.Name, EntryAttach)] = b
		}
	}
	if !haveManifest {
		return nil, fmt.Errorf("%w: 缺少 manifest.json", ErrBadFormat)
	}
	c.DocVersion = c.Manifest.DocVersion
	if c.Manifest.MindmapVersion > 0 && c.Mindmap.Version == 0 {
		c.Mindmap.Version = c.Manifest.MindmapVersion
	}
	if err := Validate(c); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate 校验容器结构、9 层语义与导图引用一致性。
func Validate(c *Container) error {
	var probs []string
	m := c.Manifest
	if m.Format != "" && m.Format != FormatName {
		probs = append(probs, "manifest.format 必须为 tarsmind")
	}
	if m.FormatVersion > FormatVersion {
		probs = append(probs, fmt.Sprintf("不支持的格式版本 %d（当前支持 %d）", m.FormatVersion, FormatVersion))
	}
	if len(c.Doc) > MaxDocBytes {
		probs = append(probs, "文档正文超过大小上限")
	}
	mm := c.Mindmap
	if len(mm.Nodes) == 0 {
		probs = append(probs, "导图至少需要 1 个节点")
	}
	if len(mm.Nodes) > MaxNodes {
		probs = append(probs, fmt.Sprintf("节点数超过上限 %d", MaxNodes))
	}
	if len(mm.Edges) > MaxEdges {
		probs = append(probs, fmt.Sprintf("连线数超过上限 %d", MaxEdges))
	}
	if len(mm.Layers) > MaxLayers {
		probs = append(probs, fmt.Sprintf("层数超过上限 %d", MaxLayers))
	}
	ids := map[string]bool{}
	for _, n := range mm.Nodes {
		if n.ID == "" || len(n.ID) > MaxIDLen {
			probs = append(probs, "节点 id 为空或过长")
			continue
		}
		if ids[n.ID] {
			probs = append(probs, "节点 id 重复: "+n.ID)
		}
		ids[n.ID] = true
		if n.Layer < 0 || n.Layer >= MaxLayers {
			probs = append(probs, fmt.Sprintf("节点 %s 的层号越界: %d", n.ID, n.Layer))
		}
		if len([]rune(n.Title)) > 200 {
			probs = append(probs, "节点标题过长: "+n.ID)
		}
		if len(n.Output) > MaxTextRunes || len([]rune(n.Prompt)) > 8000 {
			probs = append(probs, "节点内容超过上限: "+n.ID)
		}
		if n.Type == "system" && n.SystemID == "" {
			probs = append(probs, "system 节点缺少 systemId: "+n.ID)
		}
	}
	for _, n := range mm.Nodes {
		if n.ParentID != "" && !ids[n.ParentID] {
			probs = append(probs, "节点 "+n.ID+" 的 parentId 不存在")
		}
	}
	for _, e := range mm.Edges {
		if e.From != "" && !ids[e.From] {
			probs = append(probs, "连线起点不存在: "+e.From)
		}
		if !ids[e.To] {
			probs = append(probs, "连线终点不存在: "+e.To)
		}
	}
	for _, ev := range c.Timeline.Events {
		if ev.NodeID != "" && !ids[ev.NodeID] {
			probs = append(probs, "时间轴事件引用了不存在的节点: "+ev.NodeID)
		}
	}
	if len(probs) > 0 {
		return errors.New("校验失败：" + strings.Join(probs, "；"))
	}
	return nil
}

// GetInfo 返回容器概要。
func GetInfo(c *Container) Info {
	sort.Strings(c.Manifest.Files)
	return Info{
		Format: FormatName, FormatVer: FormatVersion, AppVersion: c.Manifest.AppVersion,
		ID: c.Mindmap.ID, Name: c.Mindmap.Name, Positioning: c.Mindmap.Positioning,
		Nodes: len(c.Mindmap.Nodes), Layers: len(c.Mindmap.Layers), Events: len(c.Timeline.Events),
		Runs: len(c.Runs), DocBytes: len(c.Doc), Attachments: len(c.Attachments), HasDocx: len(c.Docx) > 0,
		Files: c.Manifest.Files,
	}
}

// ImportMindmapJSON 兼容网关旧版 .mindmap.json（Document 结构）并转换为当前 Mindmap。
func ImportMindmapJSON(data []byte) (Mindmap, error) {
	var raw struct {
		SchemaVersion int     `json:"schemaVersion"`
		ID            string  `json:"id"`
		Name          string  `json:"name"`
		Positioning   string  `json:"positioning"`
		Version       int     `json:"version"`
		Layers        []Layer `json:"layers"`
		Nodes         []Node  `json:"nodes"`
		Edges         []Edge  `json:"edges"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return Mindmap{}, fmt.Errorf("解析 .mindmap.json 失败: %v", err)
	}
	if len(raw.Nodes) == 0 {
		return Mindmap{}, errors.New("旧导图文件里没有节点")
	}
	mm := Mindmap{SchemaVersion: 1, ID: raw.ID, Name: raw.Name, Positioning: raw.Positioning, Version: raw.Version,
		Layers: raw.Layers, Nodes: raw.Nodes, Edges: raw.Edges, UpdatedAt: Now()}
	if mm.ID == "" {
		mm.ID = "mm-" + strings.TrimSpace(strings.ReplaceAll(Now(), ":", ""))
	}
	if mm.Name == "" {
		mm.Name = "导入的导图"
	}
	if len(mm.Layers) == 0 {
		mm.Layers = DefaultLayers()
	}
	if mm.Version <= 0 {
		mm.Version = 1
	}
	for i := range mm.Nodes {
		if mm.Nodes[i].Status == "" {
			mm.Nodes[i].Status = "pending"
		}
	}
	return mm, nil
}

// DocFromMarkdown 把文档正文转成最小 .docx（标题/段落/列表/表格单元格文本），高级样式不支持。
func ExportMarkdownDoc(c *Container) string {
	var b strings.Builder
	b.WriteString("# " + c.Mindmap.Name + "\n\n")
	b.WriteString(c.Doc)
	return b.String()
}
