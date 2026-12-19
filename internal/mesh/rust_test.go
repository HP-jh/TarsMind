package mesh

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWireJobToJobDeadline(t *testing.T) {
	j := WireJob{ID: "j1", Demand: Demand{CPU: 1, MemoryMB: 64}, MinLevel: 2,
		DeadlineMS: 1700000000000}.ToJob()
	if j.ID != "j1" || j.Demand.CPU != 1 || j.MinLevel != 2 {
		t.Fatalf("unexpected conversion: %+v", j)
	}
	if j.Deadline.UnixMilli() != 1700000000000 {
		t.Fatalf("deadline mismatch: %v", j.Deadline)
	}
	if (WireJob{ID: "j2"}).ToJob().Deadline.IsZero() != true {
		t.Fatalf("deadlineMs=0 must mean no deadline")
	}
}

func TestRustSidecarScheduleWithFakeBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake binary is POSIX-only")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "tsg-meshd")
	script := "#!/bin/sh\ncat >/dev/null\nprintf '%s' '{\"assignments\":[{\"jobId\":\"j1\",\"nodeId\":\"n1\",\"agentId\":\"a1\",\"share\":0.1,\"dominant\":\"cpu\"}],\"rejects\":[]}'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := (RustSidecar{Path: path}).Schedule(context.TODO(), WireRequest{
		Jobs:   []WireJob{{ID: "j1", Demand: Demand{CPU: 1}}},
		Offers: []Offer{{NodeID: "n1", AgentID: "a1", Capacity: Capacity{CPU: 8}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Assignments) != 1 || res.Assignments[0].JobID != "j1" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestLocateRustSidecarEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tsg-meshd")
	if err := os.WriteFile(path, []byte(""), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TSG_MESHD_BIN", path)
	if got := LocateRustSidecar(); got != path {
		t.Fatalf("LocateRustSidecar() = %q, want %q", got, path)
	}
}
