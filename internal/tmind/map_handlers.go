package tmind

import (
	"context"
	"net/http"
	"time"
)

// v0.5.0 导图快照、测试、批量应用与自动优化 HTTP 接口。

func (s *Server) handleMapTest(w http.ResponseWriter, r *http.Request, _ Identity) {
	rep, err := s.TestProjectMap(r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": rep.OK, "report": rep})
}

func (s *Server) handleMapSnapshots(w http.ResponseWriter, r *http.Request, _ Identity) {
	metas, err := s.Store.ListMapSnapshots(r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "snapshots": metas, "count": len(metas)})
}

func (s *Server) handleMapSnapshotCreate(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		Name   string `json:"name"`
		Reason string `json:"reason"`
	}
	if err := decodeBody(r, &in, 256<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	snap, metas, err := s.Store.CreateMapSnapshot(r.PathValue("id"), ident, in.Name, in.Reason, false)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "snapshot": snap.Meta(), "snapshots": metas})
}

func (s *Server) handleMapSnapshotGet(w http.ResponseWriter, r *http.Request, _ Identity) {
	snap, err := s.Store.GetMapSnapshot(r.PathValue("id"), r.PathValue("sid"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "snapshot": snap})
}

func (s *Server) handleMapRollback(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		RestoreDoc *bool  `json:"restoreDoc,omitempty"`
		Reason     string `json:"reason,omitempty"`
	}
	if err := decodeBody(r, &in, 256<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	restoreDoc := true
	if in.RestoreDoc != nil {
		restoreDoc = *in.RestoreDoc
	}
	backup, restored, wsSnap, err := s.Store.RollbackMapSnapshot(r.PathValue("id"), r.PathValue("sid"), ident, restoreDoc)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "rolledBackTo": restored.Meta(), "backupSnapshot": backup.Meta(),
		"rev": wsSnap["rev"], "mindmapVersion": wsSnap["mindmapVersion"], "docVersion": wsSnap["docVersion"],
		"org": wsSnap["org"],
	})
}

func (s *Server) handleMapApply(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in struct {
		BaseRev      int     `json:"baseRev,omitempty"`
		Ops          []MapOp `json:"ops"`
		Summary      string  `json:"summary"`
		SnapshotName string  `json:"snapshotName,omitempty"`
	}
	if err := decodeBody(r, &in, 2<<20); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.Store.ApplyMapOps(r.PathValue("id"), ident, in.BaseRev, in.Ops, in.Summary, in.SnapshotName)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "result": res})
}

func (s *Server) handleMapOptimize(w http.ResponseWriter, r *http.Request, ident Identity) {
	var in MapOptimizeRequest
	if err := decodeBody(r, &in, 512<<10); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 240*time.Second)
	defer cancel()
	res, err := s.RunMapOptimize(ctx, ident, r.PathValue("id"), in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": res.OK, "result": res, "error": res.Error})
}
