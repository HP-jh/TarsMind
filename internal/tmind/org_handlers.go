package tmind

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// org_handlers.go —— 协作组织 HTTP API（人类与外部客户端的共治入口）。

func (s *Server) orgRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/projects/{id}/org", s.hAuthed(s.handleOrgGet))
	m.HandleFunc("GET /api/org/modes", s.hAuthed(s.handleOrgModes))
	m.HandleFunc("POST /api/projects/{id}/org/plan", s.hAuthed(s.handleOrgPlan))
	m.HandleFunc("POST /api/projects/{id}/org/mode", s.hAuthed(s.handleOrgMode))
	m.HandleFunc("POST /api/projects/{id}/org/approve", s.hAuthed(s.handleOrgApprove))
	m.HandleFunc("POST /api/projects/{id}/org/cycle", s.hAuthed(s.handleOrgCycle))
	m.HandleFunc("POST /api/projects/{id}/org/replan", s.hAuthed(s.handleOrgReplan))
	m.HandleFunc("POST /api/projects/{id}/org/pause", s.hAuthed(s.handleOrgPause))
	m.HandleFunc("POST /api/projects/{id}/org/resume", s.hAuthed(s.handleOrgResume))
	m.HandleFunc("POST /api/projects/{id}/org/directives", s.hAuthed(s.handleOrgDirective))
	m.HandleFunc("POST /api/projects/{id}/org/decisions/{did}", s.hAuthed(s.handleOrgDecision))
	m.HandleFunc("POST /api/projects/{id}/org/tasks/{tid}", s.hAuthed(s.handleOrgTaskPatch))
	m.HandleFunc("POST /api/projects/{id}/org/tasks/{tid}/takeover", s.hAuthed(s.handleOrgTakeover))
	m.HandleFunc("POST /api/projects/{id}/org/reset", s.hAuthed(s.handleOrgReset))
	m.HandleFunc("GET /api/projects/{id}/org/artifacts/{aid}", s.hAuthed(s.handleOrgArtifactDownload))
}

func (s *Server) handleOrgGet(w http.ResponseWriter, r *http.Request, _ Identity) {
	org, err := s.Store.GetOrg(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": nil})
			return
		}
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org})
}

func (s *Server) handleOrgPlan(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in OrgPlanRequest
	if err := decodeBody(r, &in, 256<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// 规划可能需要几十秒；独立超时避免浏览器短暂的连接抖动打断计划生成。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	org, err := s.RunOrgPlan(ctx, ident, r.PathValue("id"), in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org})
}

func (s *Server) handleOrgApprove(w http.ResponseWriter, r *http.Request, ident Identity) {
	org, err := s.ApproveOrg(ident, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org})
}

func (s *Server) handleOrgPause(w http.ResponseWriter, r *http.Request, ident Identity) {
	org, err := s.PauseOrg(ident, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org})
}

func (s *Server) handleOrgResume(w http.ResponseWriter, r *http.Request, ident Identity) {
	org, err := s.ResumeOrg(ident, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org})
}

func (s *Server) handleOrgCycle(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in OrgCycleRequest
	if err := decodeBody(r, &in, 256<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	org, cycles, err := s.RunOrgCycles(ctx, ident, r.PathValue("id"), in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	var last *OrgCycle
	if len(cycles) > 0 {
		last = cycles[len(cycles)-1]
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org, "cycle": last, "cycles": cycles})
}

func (s *Server) handleOrgModes(w http.ResponseWriter, r *http.Request, _ Identity) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "modes": orgModePublicList()})
}

func (s *Server) handleOrgMode(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in OrgModeRequest
	if err := decodeBody(r, &in, 16<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	org, err := s.SetOrgMode(ident, r.PathValue("id"), in.Mode, in.ApplyDefaults)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org, "mode": orgModeSpec(orgModeOf(org))})
}

func (s *Server) handleOrgReplan(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in OrgReplanRequest
	if err := decodeBody(r, &in, 256<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	org, summary, err := s.RunOrgReplan(ctx, ident, r.PathValue("id"), in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org, "summary": summary})
}

func (s *Server) handleOrgDirective(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in OrgDirectiveRequest
	if err := decodeBody(r, &in, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	org, dir, err := s.AddOrgDirective(ident, r.PathValue("id"), in.Text)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org, "directive": dir})
}

func (s *Server) handleOrgDecision(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in OrgDecisionRequest
	if err := decodeBody(r, &in, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	org, dec, err := s.ResolveOrgDecision(ident, r.PathValue("id"), r.PathValue("did"), in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org, "decision": dec})
}

func (s *Server) handleOrgTaskPatch(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in OrgTaskPatch
	if err := decodeBody(r, &in, 128<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	org, task, err := s.PatchOrgTask(ident, r.PathValue("id"), r.PathValue("tid"), in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org, "task": task})
}

func (s *Server) handleOrgTakeover(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in OrgTakeoverRequest
	if err := decodeBody(r, &in, 128<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	org, task, err := s.TakeoverOrgTask(ident, r.PathValue("id"), r.PathValue("tid"), in.Note)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": org, "task": task})
}

func (s *Server) handleOrgReset(w http.ResponseWriter, r *http.Request, ident Identity) {
	if err := s.Store.ResetOrg(r.PathValue("id"), ident); err != nil {
		writeStoreErr(w, err)
		return
	}
	s.Store.Audit(ident, "org.reset", r.PathValue("id"), "重置协作组织", true)
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "org": nil})
}

func (s *Server) handleOrgArtifactDownload(w http.ResponseWriter, r *http.Request, _ Identity) {
	art, data, err := s.Store.GetOrgArtifactFile(r.PathValue("id"), r.PathValue("aid"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	ctype := "application/octet-stream"
	switch {
	case strings.HasSuffix(strings.ToLower(art.Path), ".md"), strings.HasSuffix(strings.ToLower(art.Path), ".txt"), strings.HasSuffix(strings.ToLower(art.Path), ".log"):
		ctype = "text/plain; charset=utf-8"
	case strings.HasSuffix(strings.ToLower(art.Path), ".json"):
		ctype = "application/json; charset=utf-8"
	case strings.HasSuffix(strings.ToLower(art.Path), ".html"), strings.HasSuffix(strings.ToLower(art.Path), ".htm"):
		ctype = "text/plain; charset=utf-8" // 产物只供查看/下载，不以内联 HTML 执行
	case strings.HasSuffix(strings.ToLower(art.Path), ".csv"):
		ctype = "text/csv; charset=utf-8"
	case strings.HasSuffix(strings.ToLower(art.Path), ".png"):
		ctype = "image/png"
	case strings.HasSuffix(strings.ToLower(art.Path), ".svg"):
		ctype = "image/svg+xml"
	}
	name := art.Name
	if !strings.HasSuffix(name, ".") && strings.Contains(art.Path, ".") {
		ext := art.Path[strings.LastIndex(art.Path, "."):]
		if len(ext) <= 8 && !strings.ContainsAny(ext, "/\\") {
			name += ext
		}
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", "inline; filename=\"artifact\"; filename*=UTF-8''"+url.PathEscape(name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
