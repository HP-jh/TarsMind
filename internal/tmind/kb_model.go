package tmind

import (
	"errors"
	"os"
	"strings"
)

// v0.7.0 项目知识库：零第三方依赖的本地轻量检索层。
// 内置来源（项目文档 / 思维导图 / 共享产物）按需构建索引；用户可追加笔记、本地文件或目录。
// 检索结果会注入 CEO 规划、Worker 任务上下文与 CEO 复盘，并暴露为 tm.kb_search / MCP / CLI。

const (
	KBKindDoc     = "doc"
	KBKindMindmap = "mindmap"
	KBKindShared  = "shared"
	KBKindNote    = "note"
	KBKindFile    = "file"
	KBKindFolder  = "folder"

	KBMaxSources         = 64
	KBMaxFileBytes       = 512 << 10
	KBMaxFilesPerSource  = 150
	KBMaxSourceChars     = 220_000
	KBMaxNoteChars       = 100_000
	KBChunkRunes         = 700
	KBChunkOverlap       = 90
	KBMaxChunksPerSource = 180
	KBMaxTotalChunks     = 1000
	KBMaxSearchTopK      = 20
)

type KnowledgeBase struct {
	Enabled     bool       `json:"enabled"`
	AutoDoc     bool       `json:"autoDoc"`
	AutoMindmap bool       `json:"autoMindmap"`
	AutoShared  bool       `json:"autoShared"`
	Sources     []KBSource `json:"sources,omitempty"`
	UpdatedAt   string     `json:"updatedAt,omitempty"`
}

type KBSource struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // note / file / folder（内置来源不落在这里）
	Name       string    `json:"name"`
	Path       string    `json:"path,omitempty"`
	Text       string    `json:"text,omitempty"` // 仅笔记保留原文
	Chunks     []KBChunk `json:"chunks,omitempty"`
	DocCount   int       `json:"docCount"`
	Bytes      int       `json:"bytes"`
	ChunkCount int       `json:"chunkCount"`
	AddedBy    string    `json:"addedBy,omitempty"`
	AddedAt    string    `json:"addedAt,omitempty"`
	UpdatedAt  string    `json:"updatedAt,omitempty"`
	Error      string    `json:"error,omitempty"`
}

type KBChunk struct {
	Title   string `json:"title,omitempty"`
	Path    string `json:"path,omitempty"`
	Ordinal int    `json:"ordinal"`
	Text    string `json:"text"`
}

type KBSourceMeta struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Path       string `json:"path,omitempty"`
	Builtin    bool   `json:"builtin,omitempty"`
	DocCount   int    `json:"docCount"`
	ChunkCount int    `json:"chunkCount"`
	Bytes      int    `json:"bytes"`
	AddedBy    string `json:"addedBy,omitempty"`
	AddedAt    string `json:"addedAt,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
	Error      string `json:"error,omitempty"`
}

type KBStats struct {
	Sources int `json:"sources"`
	Docs    int `json:"docs"`
	Chunks  int `json:"chunks"`
	Bytes   int `json:"bytes"`
}

type KBView struct {
	Enabled     bool           `json:"enabled"`
	AutoDoc     bool           `json:"autoDoc"`
	AutoMindmap bool           `json:"autoMindmap"`
	AutoShared  bool           `json:"autoShared"`
	UpdatedAt   string         `json:"updatedAt,omitempty"`
	Sources     []KBSourceMeta `json:"sources"`
	Stats       KBStats        `json:"stats"`
}

type KBAddRequest struct {
	Kind    string `json:"kind"` // note / file / folder
	Name    string `json:"name,omitempty"`
	Path    string `json:"path,omitempty"`
	Content string `json:"content,omitempty"`
}

type KBSearchRequest struct {
	Query string `json:"query"`
	TopK  int    `json:"topK,omitempty"`
}

type KBHit struct {
	SourceID string  `json:"sourceId"`
	Source   string  `json:"source"`
	Kind     string  `json:"kind"`
	Title    string  `json:"title"`
	Path     string  `json:"path,omitempty"`
	ChunkID  string  `json:"chunkId"`
	Ordinal  int     `json:"ordinal"`
	Score    float64 `json:"score"`
	Snippet  string  `json:"snippet"`
	Text     string  `json:"text,omitempty"`
}

type KBSearchResult struct {
	Query   string  `json:"query"`
	TopK    int     `json:"topK"`
	Hits    []KBHit `json:"hits"`
	Stats   KBStats `json:"stats"`
	Enabled bool    `json:"enabled"`
}

func kbDefault() KnowledgeBase {
	return KnowledgeBase{Enabled: true, AutoDoc: true, AutoMindmap: true, AutoShared: true}
}

// kbOf 返回工作区知识库配置；旧项目没有 kb 字段时按“全开”的默认值处理，不落盘。
func kbOf(ws *Workspace) KnowledgeBase {
	if ws != nil && ws.KB != nil {
		return *ws.KB
	}
	return kbDefault()
}

func cloneKB(kb KnowledgeBase) KnowledgeBase {
	out := kb
	out.Sources = make([]KBSource, len(kb.Sources))
	for i, s := range kb.Sources {
		out.Sources[i] = s
		out.Sources[i].Chunks = append([]KBChunk(nil), s.Chunks...)
	}
	return out
}

func kbSnapshotLite(ws *Workspace) map[string]interface{} {
	kb := kbOf(ws)
	return map[string]interface{}{"enabled": kb.Enabled, "autoDoc": kb.AutoDoc, "autoMindmap": kb.AutoMindmap, "autoShared": kb.AutoShared, "sources": len(kb.Sources), "updatedAt": kb.UpdatedAt}
}

// UpdateKB 在 Store 锁内原子修改项目知识库；fn 返回错误时不落盘。
func (s *Store) UpdateKB(pid string, ident Identity, fn func(w *Workspace) error) (*KnowledgeBase, error) {
	if !CanWrite(ident.Role) {
		return nil, &ErrForbidden{ident.Role, "修改知识库"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.projects[pid]
	if w == nil {
		return nil, errors.New("项目不存在")
	}
	orig := w.KB
	cur := kbDefault()
	if orig != nil {
		cur = cloneKB(*orig)
	}
	// 临时替换为副本供 fn 修改，失败时还原，避免半更新状态泄漏。
	tmp := cur
	w.KB = &tmp
	if err := fn(w); err != nil {
		w.KB = orig
		return nil, err
	}
	w.KB.UpdatedAt = Now()
	w.UpdatedAt = Now()
	s.persistLocked(w)
	cp := cloneKB(*w.KB)
	s.emit(w, "kb", map[string]interface{}{"updatedAt": cp.UpdatedAt, "sources": len(cp.Sources), "enabled": cp.Enabled})
	return &cp, nil
}

// ensureKBInPlace 确保工作区有派生 KB（用于直接修改时）。
func ensureKBInPlace(w *Workspace) *KnowledgeBase {
	if w.KB == nil {
		kb := kbDefault()
		w.KB = &kb
	}
	if w.KB.Sources == nil {
		w.KB.Sources = []KBSource{}
	}
	return w.KB
}

// resolveKBUserPath 展开 ~ 并把相对路径按用户主目录解析。
func resolveKBUserPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("路径不能为空")
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("无法获取用户主目录")
		}
		if raw == "~" {
			raw = home
		} else {
			raw = home + string(os.PathSeparator) + raw[2:]
		}
	}
	return raw, nil
}
