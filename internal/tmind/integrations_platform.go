package tmind

import (
	"errors"
	"strings"
)

// integrations_platform.go —— v0.7.0 外部助手/OpenClaw 桥接所需的平台层状态与原子更新。

// AssistantLink 记录当前助手（如豆包办公）连接 TarsMind 的登记信息，不含任何密钥。
type AssistantLink struct {
	Connected   bool   `json:"connected"`
	Name        string `json:"name,omitempty"`
	Client      string `json:"client,omitempty"`
	Via         string `json:"via,omitempty"` // mcp / cli / mcp+cli
	Note        string `json:"note,omitempty"`
	ConnectedAt string `json:"connectedAt,omitempty"`
	LastSeen    string `json:"lastSeen,omitempty"`
}

func (p *Platform) AssistantLinkInfo() AssistantLink {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.state.AssistantLink == nil {
		return AssistantLink{}
	}
	return *p.state.AssistantLink
}

func (p *Platform) SetAssistantLink(link AssistantLink) (AssistantLink, error) {
	name := strings.TrimSpace(link.Name)
	if name == "" {
		name = "豆包助手（当前会话）"
	}
	client := strings.TrimSpace(link.Client)
	if client == "" {
		client = "doubao-work"
	}
	via := strings.TrimSpace(link.Via)
	if via == "" {
		via = "mcp+cli"
	}
	now := Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	prev := AssistantLink{}
	if p.state.AssistantLink != nil {
		prev = *p.state.AssistantLink
	}
	connectedAt := prev.ConnectedAt
	if connectedAt == "" || !prev.Connected || !link.Connected {
		connectedAt = now
	}
	cp := AssistantLink{Connected: true, Name: name, Client: client, Via: via, Note: orgSnippet(strings.TrimSpace(link.Note), 300), ConnectedAt: connectedAt, LastSeen: now}
	p.state.AssistantLink = &cp
	if err := p.persistLocked(); err != nil {
		return AssistantLink{}, err
	}
	return cp, nil
}

func (p *Platform) DisconnectAssistantLink() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state.AssistantLink == nil {
		return nil
	}
	cp := *p.state.AssistantLink
	cp.Connected = false
	p.state.AssistantLink = &cp
	return p.persistLocked()
}

// UpsertServer 按 ID 或名称原子新增/更新一个 MCP 服务器定义（用于自动注册 OpenClaw 桥）。
// 已存在且关键连接参数变化时会清空旧工具缓存，等待重新发现。
func (p *Platform) UpsertServer(in MCPServer) (MCPServer, bool, error) {
	if strings.TrimSpace(in.Name) == "" {
		return MCPServer{}, false, errors.New("name 不能为空")
	}
	in.Transport = strings.ToLower(strings.TrimSpace(in.Transport))
	if in.Transport == "" {
		in.Transport = "http"
	}
	if in.Transport != "http" && in.Transport != "stdio" {
		return MCPServer{}, false, errors.New("transport 仅支持 http / stdio")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	idx := -1
	for i := range p.state.Servers {
		if in.ID != "" && p.state.Servers[i].ID == in.ID {
			idx = i
			break
		}
		if p.state.Servers[i].Name == in.Name {
			idx = i
			break
		}
	}
	created := idx < 0
	if created {
		if in.ID == "" {
			in.ID = randID("mcp", 6)
		}
		in.CreatedAt = nowStamp()
		in.Tools = nil
		in.Status = "configured"
		in.LastError = ""
		in.LastProbe = ""
		p.state.Servers = append(p.state.Servers, in)
	} else {
		old := p.state.Servers[idx]
		changed := old.Transport != in.Transport || old.URL != in.URL || old.Command != in.Command || strings.Join(old.Args, "\x00") != strings.Join(in.Args, "\x00")
		if in.ID == "" {
			in.ID = old.ID
		}
		if in.CreatedAt == "" {
			in.CreatedAt = old.CreatedAt
		}
		if changed {
			in.Tools = nil
			in.Status = "configured"
			in.LastError = ""
			in.LastProbe = ""
		} else {
			in.Tools = old.Tools
			in.Status = old.Status
			in.LastProbe = old.LastProbe
			in.LastError = old.LastError
		}
		p.state.Servers[idx] = in
	}
	if err := p.persistLocked(); err != nil {
		return MCPServer{}, false, err
	}
	out := in
	return out, created, nil
}

// RemoveServersByName 删除指定名称的 MCP 服务器，返回删除数量。
func (p *Platform) RemoveServersByName(names ...string) (int, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[strings.TrimSpace(n)] = true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := p.state.Servers[:0]
	removed := 0
	for _, srv := range p.state.Servers {
		if want[srv.Name] {
			removed++
			continue
		}
		kept = append(kept, srv)
	}
	p.state.Servers = kept
	if removed == 0 {
		return 0, nil
	}
	return removed, p.persistLocked()
}
