package tmind

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// kb_engine.go —— 知识库索引、检索与上下文注入（纯标准库）。

var kbTextExts = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true, ".org": true, ".log": true,
	".json": true, ".jsonl": true, ".yaml": true, ".yml": true, ".toml": true, ".csv": true, ".tsv": true,
	".go": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".tsx": true, ".jsx": true,
	".py": true, ".rs": true, ".java": true, ".kt": true, ".swift": true, ".c": true, ".h": true,
	".cpp": true, ".hpp": true, ".cs": true, ".sh": true, ".ps1": true, ".bat": true, ".sql": true,
	".html": true, ".htm": true, ".css": true, ".xml": true, ".proto": true, ".gradle": true, ".properties": true,
}

var kbSkipDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, "node_modules": true, "vendor": true, "dist": true,
	"build": true, "target": true, ".obsidian": true, ".venv": true, "venv": true, "__pycache__": true,
	".idea": true, ".vscode": true, "coverage": true, ".next": true, ".cache": true,
}

func kbLooksSecretName(name string) bool {
	low := strings.ToLower(name)
	base := filepath.Base(low)
	if strings.HasPrefix(base, ".env") || strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") {
		return true
	}
	for _, suf := range []string{".pem", ".key", ".pfx", ".p12", ".jks", ".keystore", ".crt"} {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	for _, word := range []string{"credential", "secret", "password", "access-key", "private-key"} {
		if strings.Contains(base, word) {
			return true
		}
	}
	return false
}

func kbIsTextPath(path string) bool {
	if kbLooksSecretName(path) {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	return kbTextExts[ext]
}

// kbReadTextFile 读取文本文件：限制大小、UTF-8 校验、去除 NUL、截断到 KBMaxSourceChars。
func kbReadTextFile(path string) (string, int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, errors.New("不是普通文件")
	}
	if info.Size() > KBMaxFileBytes {
		return "", 0, fmt.Errorf("文件超过 %d KiB 上限", KBMaxFileBytes>>10)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	if len(b) == 0 {
		return "", 0, errors.New("文件为空")
	}
	if strings.ContainsRune(string(b), 0) {
		return "", 0, errors.New("疑似二进制文件，已跳过")
	}
	if !utf8.Valid(b) {
		return "", 0, errors.New("不是合法 UTF-8 文本，已跳过")
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return "", 0, errors.New("文件没有可索引的文本内容")
	}
	runes := []rune(text)
	if len(runes) > KBMaxSourceChars {
		text = string(runes[:KBMaxSourceChars])
	}
	return text, len(b), nil
}

// kbChunkRunes 按固定窗口 + 段落/句末边界切块，相邻块保留少量重叠，便于检索命中与引用。
func kbChunkRunes(title, path, text string) []KBChunk {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return nil
	}
	runes := []rune(text)
	if len(runes) <= KBChunkRunes {
		return []KBChunk{{Title: title, Path: path, Ordinal: 0, Text: text}}
	}
	var out []KBChunk
	start := 0
	ord := 0
	for start < len(runes) && len(out) < KBMaxChunksPerSource {
		end := start + KBChunkRunes
		if end >= len(runes) {
			end = len(runes)
		} else {
			// 优先在窗口后半段找段落/句末边界，避免把句子切碎。
			lo := start + KBChunkRunes/2
			for i := end - 1; i >= lo; i-- {
				r := runes[i]
				if r == '\n' || r == '。' || r == '！' || r == '？' || r == '；' || r == '.' || r == ';' {
					end = i + 1
					break
				}
			}
		}
		part := strings.TrimSpace(string(runes[start:end]))
		if part != "" {
			out = append(out, KBChunk{Title: title, Path: path, Ordinal: ord, Text: part})
			ord++
		}
		if end >= len(runes) {
			break
		}
		next := end - KBChunkOverlap
		if next <= start {
			next = end
		}
		start = next
	}
	return out
}

// kbBuildMindmapText 把导图节点压缩成可检索文本。
func kbBuildMindmapText(ws *Workspace) string {
	var b strings.Builder
	for i := range ws.Mindmap.Nodes {
		n := &ws.Mindmap.Nodes[i]
		fmt.Fprintf(&b, "## 节点：%s（%s，%s）\n", n.Title, n.Type, n.Status)
		if strings.TrimSpace(n.Prompt) != "" {
			b.WriteString("提示词：" + orgSnippet(n.Prompt, 1200) + "\n")
		}
		if strings.TrimSpace(n.Context) != "" {
			b.WriteString("参考上下文：" + orgSnippet(n.Context, 800) + "\n")
		}
		if strings.TrimSpace(n.Output) != "" {
			b.WriteString("节点输出：" + orgSnippet(n.Output, 1200) + "\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

type kbCollectedChunk struct {
	SourceID   string
	SourceName string
	Kind       string
	Title      string
	Path       string
	ChunkID    string
	Ordinal    int
	Text       string
}

type kbCollection struct {
	chunks  []kbCollectedChunk
	sources []KBSourceMeta
	stats   KBStats
}

func (c *kbCollection) addChunk(sourceID, sourceName, kind, title, path string, ordinal int, text string) {
	if len(c.chunks) >= KBMaxTotalChunks {
		return
	}
	id := fmt.Sprintf("%s#%d", sourceID, ordinal+1)
	c.chunks = append(c.chunks, kbCollectedChunk{SourceID: sourceID, SourceName: sourceName, Kind: kind, Title: title, Path: path, ChunkID: id, Ordinal: ordinal, Text: text})
	c.stats.Chunks++
}

func (c *kbCollection) addChunks(sourceID, sourceName, kind, defaultTitle string, chunks []KBChunk, bytes int) int {
	for i, ch := range chunks {
		title := ch.Title
		if title == "" {
			title = defaultTitle
		}
		c.addChunk(sourceID, sourceName, kind, title, ch.Path, i, ch.Text)
	}
	c.stats.Bytes += bytes
	return len(chunks)
}

// kbCollect 构建当前项目的完整可检索集合（内置 + 用户来源），并生成来源摘要。
func (s *Server) kbCollect(ws *Workspace, pid string) kbCollection {
	col := kbCollection{sources: []KBSourceMeta{}, stats: KBStats{}}
	kb := kbOf(ws)

	addMeta := func(m KBSourceMeta) {
		col.sources = append(col.sources, m)
		col.stats.Sources++
		col.stats.Docs += m.DocCount
	}

	// 内置：项目文档
	if kb.AutoDoc {
		meta := KBSourceMeta{ID: "builtin:doc", Kind: KBKindDoc, Name: "项目文档", Builtin: true}
		text := strings.TrimSpace(ws.Doc)
		if text != "" {
			chunks := kbChunkRunes("项目文档", "", text)
			meta.ChunkCount = col.addChunks(meta.ID, meta.Name, meta.Kind, meta.Name, chunks, len(text))
			meta.Bytes = len(text)
			if meta.ChunkCount > 0 {
				meta.DocCount = 1
			}
		}
		addMeta(meta)
	}

	// 内置：思维导图
	if kb.AutoMindmap {
		meta := KBSourceMeta{ID: "builtin:mindmap", Kind: KBKindMindmap, Name: "思维导图", Builtin: true}
		text := kbBuildMindmapText(ws)
		if text != "" {
			chunks := kbChunkRunes("思维导图节点", "", text)
			meta.ChunkCount = col.addChunks(meta.ID, meta.Name, meta.Kind, meta.Name, chunks, len(text))
			meta.Bytes = len(text)
			if meta.ChunkCount > 0 {
				meta.DocCount = 1
			}
		}
		addMeta(meta)
	}

	// 内置：共享产物目录
	if kb.AutoShared {
		meta := KBSourceMeta{ID: "builtin:shared", Kind: KBKindShared, Name: "共享产物", Builtin: true}
		root := s.Store.sharedRoot(pid)
		_, _ = os.Stat(root)
		files := 0
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if p != root && (strings.HasPrefix(name, ".") || kbSkipDirs[name]) {
					return filepath.SkipDir
				}
				if files >= KBMaxFilesPerSource {
					return filepath.SkipAll
				}
				return nil
			}
			if files >= KBMaxFilesPerSource || !kbIsTextPath(p) {
				return nil
			}
			text, nbytes, rerr := kbReadTextFile(p)
			if rerr != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			chunks := kbChunkRunes(rel, rel, text)
			if len(chunks) > 0 {
				meta.ChunkCount += col.addChunks(meta.ID, meta.Name, meta.Kind, rel, chunks, nbytes)
				meta.Bytes += nbytes
				files++
			}
			return nil
		})
		meta.DocCount = files
		addMeta(meta)
	}

	// 用户来源（笔记 / 文件 / 目录）
	for i := range kb.Sources {
		src := &kb.Sources[i]
		meta := KBSourceMeta{ID: src.ID, Kind: src.Kind, Name: src.Name, Path: src.Path, DocCount: src.DocCount, ChunkCount: len(src.Chunks), Bytes: src.Bytes, AddedBy: src.AddedBy, AddedAt: src.AddedAt, UpdatedAt: src.UpdatedAt, Error: src.Error}
		if src.Error != "" && len(src.Chunks) == 0 {
			meta.ChunkCount = 0
		}
		for ci, ch := range src.Chunks {
			title := ch.Title
			if title == "" {
				title = src.Name
			}
			col.addChunk(src.ID, src.Name, src.Kind, title, ch.Path, ci, ch.Text)
		}
		col.stats.Docs += meta.DocCount
		col.stats.Bytes += meta.Bytes
		col.stats.Sources++
		col.sources = append(col.sources, meta)
	}
	return col
}

// kbView 返回知识库概览。
func (s *Server) kbView(ws *Workspace, pid string) KBView {
	kb := kbOf(ws)
	col := s.kbCollect(ws, pid)
	return KBView{Enabled: kb.Enabled, AutoDoc: kb.AutoDoc, AutoMindmap: kb.AutoMindmap, AutoShared: kb.AutoShared, UpdatedAt: kb.UpdatedAt, Sources: col.sources, Stats: col.stats}
}

// kbSourceFromPath 构建文件或目录来源（读取/切块在文件系统层完成，不访问网络）。
func kbSourceFromPath(kind, name, absPath, by string) (KBSource, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return KBSource{}, err
	}
	now := Now()
	src := KBSource{ID: randID("kbs", 4), Kind: kind, Path: absPath, AddedBy: by, AddedAt: now, UpdatedAt: now}
	if kind == KBKindFile {
		if !info.Mode().IsRegular() {
			return KBSource{}, errors.New("不是普通文件")
		}
		if !kbIsTextPath(absPath) {
			return KBSource{}, errors.New("不支持的文件类型（仅索引常见文本/代码/Markdown 文件）")
		}
		text, nbytes, rerr := kbReadTextFile(absPath)
		if rerr != nil {
			return KBSource{}, rerr
		}
		src.Name = strings.TrimSpace(name)
		if src.Name == "" {
			src.Name = filepath.Base(absPath)
		}
		src.Chunks = kbChunkRunes(src.Name, "", text)
		src.DocCount = 1
		src.Bytes = nbytes
		src.ChunkCount = len(src.Chunks)
		return src, nil
	}
	// folder
	if !info.IsDir() {
		return KBSource{}, errors.New("路径不是目录")
	}
	src.Name = strings.TrimSpace(name)
	if src.Name == "" {
		src.Name = filepath.Base(absPath)
	}
	root := absPath
	seen := 0
	collected := []KBChunk{}
	totalBytes := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			nm := d.Name()
			if p != root && (strings.HasPrefix(nm, ".") || kbSkipDirs[nm]) {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(root, p)
			if rel != "." && strings.Count(filepath.ToSlash(rel), "/") >= 6 {
				return filepath.SkipDir
			}
			return nil
		}
		if seen >= KBMaxFilesPerSource || len(collected) >= KBMaxChunksPerSource {
			return filepath.SkipAll
		}
		if !d.Type().IsRegular() || !kbIsTextPath(p) {
			return nil
		}
		text, nbytes, rerr := kbReadTextFile(p)
		if rerr != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		chunks := kbChunkRunes(rel, rel, text)
		if len(chunks) == 0 {
			return nil
		}
		// 单个文件内截断到剩余块数，整体不超过 KBMaxChunksPerSource。
		remain := KBMaxChunksPerSource - len(collected)
		if len(chunks) > remain {
			chunks = chunks[:remain]
		}
		for _, ch := range chunks {
			ch.Ordinal = len(collected)
			collected = append(collected, ch)
		}
		seen++
		totalBytes += nbytes
		return nil
	})
	if seen == 0 || len(collected) == 0 {
		return KBSource{}, errors.New("目录下没有可索引的文本文件（支持 .md/.txt/.json/.go/.js/.py 等常见文本，已跳过隐藏目录、密钥与二进制）")
	}
	src.Chunks = collected
	src.DocCount = seen
	src.Bytes = totalBytes
	src.ChunkCount = len(collected)
	return src, nil
}

// kbAddSource 读取文件/目录或处理笔记（在锁外完成 I/O）再原子写入知识库。
func (s *Server) kbAddSource(pid string, ident Identity, req KBAddRequest) (*KBSource, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	by := ident.DisplayName
	if by == "" {
		by = ident.Name
	}
	var src KBSource
	if kind == KBKindNote {
		content := strings.TrimSpace(strings.ReplaceAll(req.Content, "\r\n", "\n"))
		if content == "" {
			return nil, errors.New("笔记内容不能为空")
		}
		runes := []rune(content)
		if len(runes) > KBMaxNoteChars {
			content = string(runes[:KBMaxNoteChars])
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = strings.TrimSpace(strings.ReplaceAll(orgSnippet(content, 24), "\n", " "))
			if name == "" {
				name = "知识笔记"
			}
		}
		now := Now()
		chunks := kbChunkRunes(name, "", content)
		src = KBSource{ID: randID("kbs", 4), Kind: KBKindNote, Name: name, Text: content, Chunks: chunks, DocCount: 1, Bytes: len(content), ChunkCount: len(chunks), AddedBy: by, AddedAt: now, UpdatedAt: now}
	} else {
		abs, aerr := resolveKBUserPath(req.Path)
		if aerr != nil {
			return nil, aerr
		}
		if a, aabs := filepath.Abs(abs); aabs == nil {
			abs = a
		}
		pathSrc, perr := kbSourceFromPath(kind, req.Name, abs, by)
		if perr != nil {
			return nil, perr
		}
		src = pathSrc
	}
	_, err := s.Store.UpdateKB(pid, ident, func(w *Workspace) error {
		kb := ensureKBInPlace(w)
		if len(kb.Sources) >= KBMaxSources {
			return fmt.Errorf("知识库来源已达上限（%d 个）", KBMaxSources)
		}
		for _, ex := range kb.Sources {
			if ex.Kind == src.Kind && src.Path != "" && ex.Path == src.Path {
				return errors.New("该路径已在知识库中：" + src.Path)
			}
		}
		kb.Sources = append(kb.Sources, src)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &src, nil
}

// kbReindex 重新读取所有用户来源（笔记重新切块）；失败时保留旧索引并记录 Error。
func (s *Server) kbReindex(pid string, ident Identity) (*KBView, error) {
	ws, ok := s.Store.SnapshotWorkspace(pid)
	if !ok {
		return nil, errors.New("项目不存在")
	}
	kb := kbOf(ws)
	type refreshed struct {
		id      string
		ok      bool
		chunks  []KBChunk
		docs    int
		bytes   int
		errText string
	}
	updates := make(map[string]refreshed)
	for i := range kb.Sources {
		src := kb.Sources[i]
		if src.Kind == KBKindNote {
			chunks := kbChunkRunes(src.Name, "", src.Text)
			updates[src.ID] = refreshed{id: src.ID, ok: true, chunks: chunks, docs: 1, bytes: len(src.Text)}
			continue
		}
		if src.Path == "" {
			updates[src.ID] = refreshed{id: src.ID, errText: "来源缺少路径"}
			continue
		}
		fresh, err := kbSourceFromPath(src.Kind, src.Name, src.Path, src.AddedBy)
		if err != nil {
			// 保留旧索引，仅记录错误。
			updates[src.ID] = refreshed{id: src.ID, chunks: src.Chunks, docs: src.DocCount, bytes: src.Bytes, errText: err.Error()}
			continue
		}
		updates[src.ID] = refreshed{id: src.ID, ok: true, chunks: fresh.Chunks, docs: fresh.DocCount, bytes: fresh.Bytes}
	}
	if _, err := s.Store.UpdateKB(pid, ident, func(w *Workspace) error {
		kb := ensureKBInPlace(w)
		for i := range kb.Sources {
			u, found := updates[kb.Sources[i].ID]
			if !found {
				continue
			}
			if u.errText != "" {
				kb.Sources[i].Error = orgSnippet(u.errText, 240)
				continue
			}
			kb.Sources[i].Chunks = u.chunks
			kb.Sources[i].ChunkCount = len(u.chunks)
			kb.Sources[i].DocCount = u.docs
			kb.Sources[i].Bytes = u.bytes
			kb.Sources[i].Error = ""
			kb.Sources[i].UpdatedAt = Now()
		}
		return nil
	}); err != nil {
		return nil, err
	}
	ws2, _ := s.Store.SnapshotWorkspace(pid)
	v := s.kbView(ws2, pid)
	return &v, nil
}

// ---------- 检索 ----------

// kbTokenize 把中英文查询切成检索词：英文/数字按词（≥2 字符），中文按二元组（单字查询保留单字）。
func kbTokenize(q string) []string {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(t string) {
		if t == "" || seen[t] {
			return
		}
		seen[t] = true
		out = append(out, t)
	}
	runes := []rune(q)
	var ascii strings.Builder
	flushASCII := func() {
		t := ascii.String()
		ascii.Reset()
		if len([]rune(t)) >= 2 {
			add(t)
		}
	}
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.') {
			ascii.WriteRune(r)
			continue
		}
		flushASCII()
		if unicode.Is(unicode.Han, r) {
			// 收集连续中文串
			j := i
			for j < len(runes) && unicode.Is(unicode.Han, runes[j]) {
				j++
			}
			seq := runes[i:j]
			if len(seq) == 1 {
				add(string(seq))
			} else {
				for k := 0; k+1 < len(seq); k++ {
					add(string(seq[k : k+2]))
				}
			}
			i = j - 1
		}
	}
	flushASCII()
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}

func kbSnippet(text string, terms []string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 190
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	low := strings.ToLower(text)
	best := -1
	for _, t := range terms {
		if t == "" {
			continue
		}
		if idx := strings.Index(low, t); idx >= 0 {
			// 字节位置粗略换算为 rune 位置
			rpos := len([]rune(low[:idx]))
			if best < 0 || rpos < best {
				best = rpos
			}
		}
	}
	start := 0
	if best > maxRunes/2 {
		start = best - maxRunes/2
	}
	if start+maxRunes > len(runes) {
		start = len(runes) - maxRunes
	}
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
	}
	s := string(runes[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(runes) {
		s = s + "…"
	}
	return s
}

// kbSearch 在完整集合里做轻量词项匹配 + 标题加权检索。
func (s *Server) kbSearch(ws *Workspace, pid, query string, topK int) KBSearchResult {
	if topK <= 0 {
		topK = 6
	}
	if topK > KBMaxSearchTopK {
		topK = KBMaxSearchTopK
	}
	res := KBSearchResult{Query: query, TopK: topK, Hits: []KBHit{}}
	col := s.kbCollect(ws, pid)
	res.Stats = col.stats
	res.Enabled = kbOf(ws).Enabled
	terms := kbTokenize(query)
	if len(terms) == 0 || len(col.chunks) == 0 {
		return res
	}
	type scored struct {
		hit   KBHit
		score float64
		ord   int
	}
	var all []scored
	for i, ch := range col.chunks {
		textLow := strings.ToLower(ch.Text)
		titleLow := strings.ToLower(ch.Title + " " + ch.SourceName)
		score := 0.0
		matched := 0
		for _, term := range terms {
			cnt := strings.Count(textLow, term)
			tcnt := strings.Count(titleLow, term)
			if cnt == 0 && tcnt == 0 {
				continue
			}
			matched++
			// 词频有上限，避免长文堆词刷分；中文二元组与英文词同权。
			freq := cnt
			if freq > 5 {
				freq = 5
			}
			score += 1.6 + float64(freq)*0.9 + float64(tcnt)*2.2
		}
		if matched == 0 {
			continue
		}
		// 查询词覆盖率加成
		cover := float64(matched) / float64(len(terms))
		score = score * (0.65 + 0.7*cover)
		if cover >= 0.999 {
			score += 2.0
		}
		if score < 1.2 {
			continue
		}
		snippet := kbSnippet(ch.Text, terms, 200)
		hit := KBHit{SourceID: ch.SourceID, Source: ch.SourceName, Kind: ch.Kind, Title: ch.Title, Path: ch.Path, ChunkID: ch.ChunkID, Ordinal: ch.Ordinal + 1, Score: math.Round(score*100) / 100, Snippet: snippet, Text: ch.Text}
		all = append(all, scored{hit: hit, score: score, ord: i})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].score == all[j].score {
			return all[i].ord < all[j].ord
		}
		return all[i].score > all[j].score
	})
	if len(all) > topK {
		all = all[:topK]
	}
	for _, it := range all {
		res.Hits = append(res.Hits, it.hit)
	}
	return res
}

// kbContextFor 构造注入提示词的知识库参考块；知识库关闭或无命中时返回空串。
func (s *Server) kbContextFor(ws *Workspace, pid, query string, maxHits, maxRunes int) string {
	if ws == nil {
		return ""
	}
	if kb := kbOf(ws); !kb.Enabled {
		return ""
	}
	if maxHits <= 0 {
		maxHits = 5
	}
	if maxRunes <= 0 {
		maxRunes = 2600
	}
	r := s.kbSearch(ws, pid, query, maxHits)
	if len(r.Hits) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("【项目知识库参考（检索命中，可在结论中用 [KB:来源名#序号] 引用；若与任务无关可忽略）】\n")
	used := 0
	for _, h := range r.Hits {
		label := h.Source
		if h.Title != "" && h.Title != h.Source {
			label += " / " + h.Title
		}
		entry := fmt.Sprintf("[KB:%s#%d] %s\n%s\n", h.Source, h.Ordinal, label, orgSnippet(h.Text, 620))
		used += len([]rune(entry))
		if used > maxRunes {
			break
		}
		b.WriteString(entry)
	}
	return b.String()
}

// kbToolSearchJSON 为 tm.kb_search 工具提供 JSON 文本输出（带引用标签提示）。
func (s *Server) kbToolSearchJSON(ws *Workspace, pid, query string, topK int) string {
	r := s.kbSearch(ws, pid, query, topK)
	if len(r.Hits) > 32 {
		r.Hits = r.Hits[:32]
	}
	for i := range r.Hits {
		r.Hits[i].Text = orgSnippet(r.Hits[i].Text, 900)
	}
	return mustJSONString(map[string]interface{}{
		"ok": true, "query": r.Query, "enabled": r.Enabled, "stats": r.Stats,
		"hits": r.Hits, "tips": "结论中可用 [KB:来源名#序号] 标注引用，例如 [KB:项目文档#2]",
	})
}
