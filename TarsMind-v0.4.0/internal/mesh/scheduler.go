package mesh

// scheduler.go —— v5.4 单机可验证的资源调度内核。
//
// 边界：只做“给定候选节点与任务，算出放置结果”，不做网络传输、不做中心
// 协调、不读取远端状态。跨机时由 Rust tsg-meshd 负责把 Offer 采样回来；
// 本地先用同一套 DRF 口径做单机多进程闭环，避免调度逻辑只存在于文档里。
//
// 排序口径：优先级高者先放，同优先级按截止时间早者先放；每个任务在满足
// 等级/能力/容量的候选里，选“放置后主导资源占比最小”的节点，平局时选
// 延迟更低、等级更高者。这样不会把一个小任务塞进已经快满的 GPU 节点。

import (
	"fmt"
	"sort"
	"time"
)

// Capacity 节点可分配资源。单位由调用方约定：CPU 核、Memory MB、GPU 卡。
type Capacity struct {
	CPU      int `json:"cpu"`
	MemoryMB int `json:"memoryMB"`
	GPU      int `json:"gpu"`
}

// Demand 任务资源需求。
type Demand struct {
	CPU      int `json:"cpu"`
	MemoryMB int `json:"memoryMB"`
	GPU      int `json:"gpu"`
}

// Offer 一个候选节点/智能体的当前资源快照。
type Offer struct {
	NodeID    string   `json:"nodeId"`
	AgentID   string   `json:"agentId"`
	Level     int      `json:"level"`
	Caps      []string `json:"caps,omitempty"`
	Capacity  Capacity `json:"capacity"`
	Used      Capacity `json:"used"`
	LatencyMS int      `json:"latencyMs,omitempty"`
}

// Job 待放置任务。
type Job struct {
	ID           string    `json:"id"`
	Demand       Demand    `json:"demand"`
	MinLevel     int       `json:"minLevel"`
	RequiredCaps []string  `json:"requiredCaps,omitempty"`
	Priority     int       `json:"priority"`
	Deadline     time.Time `json:"deadline"`
}

// Assignment 放置结果。
type Assignment struct {
	JobID    string  `json:"jobId"`
	NodeID   string  `json:"nodeId"`
	AgentID  string  `json:"agentId"`
	Share    float64 `json:"share"`    // 放置后的主导资源占比（0-1+）
	Dominant string  `json:"dominant"` // cpu / memory / gpu
}

// Reject 无法放置的任务及稳定原因码。
type Reject struct {
	JobID  string `json:"jobId"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

func (c Capacity) valid() bool {
	return c.CPU >= 0 && c.MemoryMB >= 0 && c.GPU >= 0
}

func (d Demand) valid() bool {
	return d.CPU >= 0 && d.MemoryMB >= 0 && d.GPU >= 0
}

func (d Demand) zero() bool {
	return d.CPU == 0 && d.MemoryMB == 0 && d.GPU == 0
}

// fits 判断剩余容量是否覆盖需求。容量为 0 表示该节点不提供这类资源，
// 需求为 0 时不要求。
func (o Offer) fits(d Demand) bool {
	if d.CPU > o.Capacity.CPU-o.Used.CPU {
		return false
	}
	if d.MemoryMB > o.Capacity.MemoryMB-o.Used.MemoryMB {
		return false
	}
	if d.GPU > o.Capacity.GPU-o.Used.GPU {
		return false
	}
	return true
}

func dominantShare(used, cap Capacity) (string, float64) {
	// 分母为 0 的资源不参与主导资源比较；全部为 0 时返回 0。
	var best string
	var share float64
	if cap.CPU > 0 {
		best, share = "cpu", float64(used.CPU)/float64(cap.CPU)
	}
	if cap.MemoryMB > 0 {
		s := float64(used.MemoryMB) / float64(cap.MemoryMB)
		if best == "" || s > share {
			best, share = "memory", s
		}
	}
	if cap.GPU > 0 {
		s := float64(used.GPU) / float64(cap.GPU)
		if best == "" || s > share {
			best, share = "gpu", s
		}
	}
	return best, share
}

func hasCaps(offer Offer, required []string) bool {
	if len(required) == 0 {
		return true
	}
	set := make(map[string]struct{}, len(offer.Caps))
	for _, c := range offer.Caps {
		set[c] = struct{}{}
	}
	for _, c := range required {
		if _, ok := set[c]; !ok {
			return false
		}
	}
	return true
}

func copyOffer(o Offer) Offer {
	o.Caps = append([]string(nil), o.Caps...)
	return o
}

// Schedule 按 DRF 口径放置任务。now 用于截止时间判断；零值 Deadline 视为无截止。
// 返回的 Assignment 与 Reject 均按输入任务顺序稳定输出，便于审计比对。
func Schedule(jobs []Job, offers []Offer, now time.Time) ([]Assignment, []Reject) {
	candidates := make([]Offer, 0, len(offers))
	for _, o := range offers {
		if o.NodeID == "" || o.AgentID == "" {
			continue
		}
		if !o.Capacity.valid() || !o.Used.valid() {
			continue
		}
		candidates = append(candidates, copyOffer(o))
	}

	order := make([]int, len(jobs))
	for i := range jobs {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := jobs[order[i]], jobs[order[j]]
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if !a.Deadline.Equal(b.Deadline) {
			return a.Deadline.Before(b.Deadline)
		}
		return a.ID < b.ID
	})

	assignments := make(map[string]Assignment, len(jobs))
	rejects := make(map[string]Reject, len(jobs))
	for _, idx := range order {
		job := jobs[idx]
		if job.ID == "" {
			rejects[job.ID] = Reject{JobID: job.ID, Code: "job_id", Reason: "任务 id 不能为空"}
			continue
		}
		if !job.Demand.valid() || job.Demand.zero() {
			rejects[job.ID] = Reject{JobID: job.ID, Code: "job_demand", Reason: "资源需求非法或为空"}
			continue
		}
		if !job.Deadline.IsZero() && !now.IsZero() && now.After(job.Deadline) {
			rejects[job.ID] = Reject{JobID: job.ID, Code: "job_deadline", Reason: "任务已过截止时间"}
			continue
		}
		best := -1
		var bestShare float64
		var bestDominant string
		for i, o := range candidates {
			if o.Level < job.MinLevel || !hasCaps(o, job.RequiredCaps) || !o.fits(job.Demand) {
				continue
			}
			nextUsed := Capacity{
				CPU:      o.Used.CPU + job.Demand.CPU,
				MemoryMB: o.Used.MemoryMB + job.Demand.MemoryMB,
				GPU:      o.Used.GPU + job.Demand.GPU,
			}
			dom, share := dominantShare(nextUsed, o.Capacity)
			if best < 0 || share < bestShare ||
				(share == bestShare && (o.LatencyMS < candidates[best].LatencyMS ||
					(o.LatencyMS == candidates[best].LatencyMS && o.Level > candidates[best].Level))) {
				best, bestShare, bestDominant = i, share, dom
			}
		}
		if best < 0 {
			rejects[job.ID] = Reject{JobID: job.ID, Code: "no_capacity", Reason: "没有满足等级/能力/容量的节点"}
			continue
		}
		chosen := &candidates[best]
		chosen.Used.CPU += job.Demand.CPU
		chosen.Used.MemoryMB += job.Demand.MemoryMB
		chosen.Used.GPU += job.Demand.GPU
		assignments[job.ID] = Assignment{
			JobID:    job.ID,
			NodeID:   chosen.NodeID,
			AgentID:  chosen.AgentID,
			Share:    bestShare,
			Dominant: bestDominant,
		}
	}

	outA := make([]Assignment, 0, len(assignments))
	outR := make([]Reject, 0, len(rejects))
	for _, job := range jobs {
		if a, ok := assignments[job.ID]; ok {
			outA = append(outA, a)
			continue
		}
		if r, ok := rejects[job.ID]; ok {
			outR = append(outR, r)
			continue
		}
		outR = append(outR, Reject{JobID: job.ID, Code: "internal", Reason: fmt.Sprintf("任务 %s 未产生结果", job.ID)})
	}
	return outA, outR
}
