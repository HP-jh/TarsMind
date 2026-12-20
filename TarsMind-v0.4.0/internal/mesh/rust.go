package mesh

// rust.go —— Go 控制面对 Rust tsg-meshd sidecar 的进程边界。
//
// 设计约束：Rust 不通过 cgo 进入 Go 主二进制，Go 主二进制继续零第三方
// 依赖。这里只负责定位独立可执行文件、用 JSON over stdin/stdout 调用，
// 以及把稳定错误带回调用方；找不到 sidecar 时由调用方决定是否回退到
// Go 单机 DRF，而不是静默假装跨机调度已可用。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// WireJob 是 sidecar 的 JSON 任务信封；deadlineMs=0 表示无截止。
type WireJob struct {
	ID           string   `json:"id"`
	Demand       Demand   `json:"demand"`
	MinLevel     int      `json:"minLevel"`
	RequiredCaps []string `json:"requiredCaps,omitempty"`
	Priority     int      `json:"priority"`
	DeadlineMS   int64    `json:"deadlineMs"`
}

// WireRequest 是 sidecar 的调度请求信封。
type WireRequest struct {
	NowMS  int64     `json:"nowMs"`
	Jobs   []WireJob `json:"jobs"`
	Offers []Offer   `json:"offers"`
}

// WireResult 是 sidecar 的调度响应信封。
type WireResult struct {
	Assignments []Assignment `json:"assignments"`
	Rejects     []Reject     `json:"rejects"`
}

// ToJob 把 wire 信封转成 Go 调度器使用的 Job；用于 sidecar 不可用时回退。
func (w WireJob) ToJob() Job {
	j := Job{
		ID:           w.ID,
		Demand:       w.Demand,
		MinLevel:     w.MinLevel,
		RequiredCaps: append([]string(nil), w.RequiredCaps...),
		Priority:     w.Priority,
	}
	if w.DeadlineMS > 0 {
		j.Deadline = time.UnixMilli(w.DeadlineMS)
	}
	return j
}

// RustSidecar 绑定一个已定位的 sidecar 可执行文件。
type RustSidecar struct {
	Path string
}

// LocateRustSidecar 依次查找 TSG_MESHD_BIN、可执行文件同目录、当前目录和
// 仓库内 cargo target。返回空字符串表示未安装；调用方不得把空路径当成可用。
func LocateRustSidecar() string {
	if p := strings.TrimSpace(os.Getenv("TSG_MESHD_BIN")); p != "" {
		if isFile(p) {
			return p
		}
	}
	names := []string{"tsg-meshd", "tsg-meshd.exe"}
	var roots []string
	if exe, err := os.Executable(); err == nil {
		roots = append(roots, filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil {
		roots = append(roots, cwd)
	}
	for _, root := range roots {
		for _, name := range names {
			for _, rel := range [][]string{
				{name},
				{"mesh", "tsg-meshd", "target", "release", name},
				{"mesh", "tsg-meshd", "target", "debug", name},
			} {
				p := filepath.Join(append([]string{root}, rel...)...)
				if isFile(p) {
					return p
				}
			}
		}
	}
	return ""
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// Version 调用 sidecar --version；超时由调用方 context 控制。
func (r RustSidecar) Version(ctx context.Context) (string, error) {
	if r.Path == "" {
		return "", errors.New("tsg-meshd not found")
	}
	out, err := exec.CommandContext(ctx, r.Path, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("tsg-meshd --version: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Schedule 用 sidecar 做一次 DRF 放置。失败时返回错误，不吞掉 stderr。
func (r RustSidecar) Schedule(ctx context.Context, req WireRequest) (WireResult, error) {
	var out WireResult
	if r.Path == "" {
		return out, errors.New("tsg-meshd not found")
	}
	if req.NowMS == 0 {
		req.NowMS = time.Now().UnixMilli()
	}
	body, err := json.Marshal(req)
	if err != nil {
		return out, fmt.Errorf("encode mesh request: %w", err)
	}
	cmd := exec.CommandContext(ctx, r.Path)
	cmd.Stdin = bytes.NewReader(body)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("tsg-meshd schedule: %w", errors.New(msg))
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return out, fmt.Errorf("decode mesh result: %w", err)
	}
	return out, nil
}

// Supported 用于状态页：二进制存在且能在超时内返回版本。
func (r RustSidecar) Supported(ctx context.Context) bool {
	if r.Path == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := r.Version(ctx)
	return err == nil
}

// Platform 返回 sidecar 构建目标，仅用于状态展示。
func Platform() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}
