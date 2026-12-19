package mesh

import (
	"testing"
	"time"
)

func TestSchedulePicksLeastLoaded(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	offers := []Offer{
		{NodeID: "n1", AgentID: "a1", Level: LevelExecute, Capacity: Capacity{CPU: 8, MemoryMB: 16384, GPU: 1}, Used: Capacity{CPU: 7, MemoryMB: 15000, GPU: 1}},
		{NodeID: "n2", AgentID: "a2", Level: LevelExecute, Capacity: Capacity{CPU: 8, MemoryMB: 16384, GPU: 1}, Used: Capacity{CPU: 1, MemoryMB: 2000, GPU: 0}},
	}
	jobs := []Job{{ID: "j1", Demand: Demand{CPU: 1, MemoryMB: 1024, GPU: 1}, MinLevel: LevelExecute}}
	as, rs := Schedule(jobs, offers, now)
	if len(rs) != 0 || len(as) != 1 {
		t.Fatalf("as=%v rs=%v", as, rs)
	}
	if as[0].NodeID != "n2" {
		t.Fatalf("应选负载更低的 n2，得到 %+v", as[0])
	}
}

func TestScheduleRejectsCapacityAndCaps(t *testing.T) {
	offers := []Offer{
		{NodeID: "n1", AgentID: "a1", Level: LevelRead, Capacity: Capacity{CPU: 4, MemoryMB: 4096, GPU: 0}},
	}
	jobs := []Job{
		{ID: "need-gpu", Demand: Demand{CPU: 1, MemoryMB: 512, GPU: 1}, MinLevel: LevelRead},
		{ID: "need-cap", Demand: Demand{CPU: 1, MemoryMB: 512}, MinLevel: LevelRead, RequiredCaps: []string{"vision"}},
		{ID: "low-level", Demand: Demand{CPU: 1, MemoryMB: 512}, MinLevel: LevelAdmin},
	}
	as, rs := Schedule(jobs, offers, time.Time{})
	if len(as) != 0 || len(rs) != 3 {
		t.Fatalf("as=%v rs=%v", as, rs)
	}
	if rs[0].Code != "no_capacity" || rs[1].Code != "no_capacity" || rs[2].Code != "no_capacity" {
		t.Fatalf("拒绝原因不稳定: %+v", rs)
	}
}

func TestSchedulePriorityWinsScarceGPU(t *testing.T) {
	offers := []Offer{
		{NodeID: "gpu", AgentID: "a", Level: LevelExecute, Capacity: Capacity{CPU: 8, MemoryMB: 8192, GPU: 1}},
	}
	jobs := []Job{
		{ID: "low", Priority: 1, Demand: Demand{CPU: 1, MemoryMB: 512, GPU: 1}, MinLevel: LevelExecute},
		{ID: "high", Priority: 10, Demand: Demand{CPU: 1, MemoryMB: 512, GPU: 1}, MinLevel: LevelExecute},
	}
	as, rs := Schedule(jobs, offers, time.Time{})
	if len(as) != 1 || len(rs) != 1 {
		t.Fatalf("as=%v rs=%v", as, rs)
	}
	if as[0].JobID != "high" || rs[0].JobID != "low" {
		t.Fatalf("高优先级应先拿到 GPU: as=%v rs=%v", as, rs)
	}
}

func TestScheduleDeadlineAndTieBreak(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	offers := []Offer{
		{NodeID: "slow", AgentID: "a", Level: LevelExecute, Capacity: Capacity{CPU: 4, MemoryMB: 4096}, LatencyMS: 40},
		{NodeID: "fast", AgentID: "b", Level: LevelExecute, Capacity: Capacity{CPU: 4, MemoryMB: 4096}, LatencyMS: 10},
	}
	jobs := []Job{
		{ID: "late", Demand: Demand{CPU: 1, MemoryMB: 256}, MinLevel: LevelExecute, Deadline: now.Add(-time.Minute)},
		{ID: "ok", Demand: Demand{CPU: 1, MemoryMB: 256}, MinLevel: LevelExecute, Deadline: now.Add(time.Minute)},
	}
	as, rs := Schedule(jobs, offers, now)
	if len(as) != 1 || as[0].JobID != "ok" || as[0].NodeID != "fast" {
		t.Fatalf("as=%v rs=%v", as, rs)
	}
	if len(rs) != 1 || rs[0].Code != "job_deadline" {
		t.Fatalf("过期任务应被拒绝: %+v", rs)
	}
}
