package tmind

import (
	"errors"
	"net/http"
	"strings"
)

// kb_handlers.go —— 项目知识库 REST API（v0.7.0）。

func (s *Server) kbRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/projects/{id}/kb", s.hAuthed(s.handleKBGet))
	m.HandleFunc("PUT /api/projects/{id}/kb/settings", s.hAuthed(s.handleKBSettings))
	m.HandleFunc("POST /api/projects/{id}/kb/sources", s.hAuthed(s.handleKBSourceAdd))
	m.HandleFunc("DELETE /api/projects/{id}/kb/sources/{sid}", s.hAuthed(s.handleKBSourceDelete))
	m.HandleFunc("POST /api/projects/{id}/kb/reindex", s.hAuthed(s.handleKBReindex))
	m.HandleFunc("POST /api/projects/{id}/kb/search", s.hAuthed(s.handleKBSearch))
}

func (s *Server) kbViewForPID(pid string) (*KBView, error) {
	ws, ok := s.Store.SnapshotWorkspace(pid)
	if !ok {
		return nil, errors.New("项目不存在")
	}
	v := s.kbView(ws, pid)
	return &v, nil
}

func (s *Server) handleKBGet(w http.ResponseWriter, r *http.Request, _ Identity) {
	v, err := s.kbViewForPID(r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "kb": v})
}

func (s *Server) handleKBSettings(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		Enabled     *bool `json:"enabled"`
		AutoDoc     *bool `json:"autoDoc"`
		AutoMindmap *bool `json:"autoMindmap"`
		AutoShared  *bool `json:"autoShared"`
	}
	if err := decodeBody(r, &in, 16<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pid := r.PathValue("id")
	if _, err := s.Store.UpdateKB(pid, ident, func(w *Workspace) error {
		kb := ensureKBInPlace(w)
		if in.Enabled != nil {
			kb.Enabled = *in.Enabled
		}
		if in.AutoDoc != nil {
			kb.AutoDoc = *in.AutoDoc
		}
		if in.AutoMindmap != nil {
			kb.AutoMindmap = *in.AutoMindmap
		}
		if in.AutoShared != nil {
			kb.AutoShared = *in.AutoShared
		}
		return nil
	}); err != nil {
		writeStoreErr(w, err)
		return
	}
	v, err := s.kbViewForPID(pid)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "kb.settings", pid, "更新知识库融合设置", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "kb": v})
}

func (s *Server) handleKBSourceAdd(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in KBAddRequest
	if err := decodeBody(r, &in, 512<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pid := r.PathValue("id")
	src, err := s.kbAddSource(pid, ident, in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	v, _ := s.kbViewForPID(pid)
	s.Store.Audit(ident, "kb.source.add", pid, src.Kind+":"+src.Name, true)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "source": map[string]interface{}{"id": src.ID, "kind": src.Kind, "name": src.Name, "path": src.Path, "docCount": src.DocCount, "chunkCount": len(src.Chunks), "bytes": src.Bytes, "error": src.Error},
		"kb": v,
	})
}

func (s *Server) handleKBSourceDelete(w http.ResponseWriter, r *http.Request, ident Identity) {
	pid := r.PathValue("id")
	sid := r.PathValue("sid")
	if strings.HasPrefix(sid, "builtin:") {
		writeErr(w, http.StatusBadRequest, "内置来源不能删除，可在知识库设置中关闭对应自动融合开关")
		return
	}
	removed := false
	if _, err := s.Store.UpdateKB(pid, ident, func(w *Workspace) error {
		kb := ensureKBInPlace(w)
		for i := range kb.Sources {
			if kb.Sources[i].ID == sid {
				kb.Sources = append(kb.Sources[:i], kb.Sources[i+1:]...)
				removed = true
				return nil
			}
		}
		return errors.New("知识来源不存在: " + sid)
	}); err != nil {
		writeStoreErr(w, err)
		return
	}
	if removed {
		s.Store.Audit(ident, "kb.source.delete", pid, sid, true)
	}
	v, _ := s.kbViewForPID(pid)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "kb": v})
}

func (s *Server) handleKBReindex(w http.ResponseWriter, r *http.Request, ident Identity) {
	pid := r.PathValue("id")
	v, err := s.kbReindex(pid, ident)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "kb.reindex", pid, "重建知识库索引", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "kb": v})
}

func (s *Server) handleKBSearch(w http.ResponseWriter, r *http.Request, _ Identity) {
	var in KBSearchRequest
	if err := decodeBody(r, &in, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Query = strings.TrimSpace(in.Query)
	if in.Query == "" {
		writeErr(w, http.StatusBadRequest, "query 不能为空")
		return
	}
	if len([]rune(in.Query)) > 500 {
		in.Query = string([]rune(in.Query)[:500])
	}
	pid := r.PathValue("id")
	ws, ok := s.Store.SnapshotWorkspace(pid)
	if !ok {
		writeStoreErr(w, errors.New("项目不存在"))
		return
	}
	res := s.kbSearch(ws, pid, in.Query, in.TopK)
	for i := range res.Hits {
		res.Hits[i].Text = orgSnippet(res.Hits[i].Text, 1200)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "query": res.Query, "topK": res.TopK, "enabled": res.Enabled, "stats": res.Stats, "hits": res.Hits})
}
