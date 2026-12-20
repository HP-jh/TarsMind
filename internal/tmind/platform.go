package tmind

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// 平台层：模型提供商、MCP 服务器、可调用智能体、链路与对话记录。
// 统一持久化到 <data>/platform.json（0600）；密钥字段只存密文。

type ModelProvider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // openai / anthropic
	BaseURL   string `json:"baseUrl"`
	Model     string `json:"model"`
	KeyMasked string `json:"keyMasked,omitempty"`
	KeySealed string `json:"keySealed,omitempty"`
	Status    string `json:"status"` // configured / reachable / unreachable
	LastProbe string `json:"lastProbe,omitempty"`
	LastError string `json:"lastError,omitempty"`
	CreatedAt string `json:"createdAt"`
	HasKey    bool   `json:"hasKey"`
	// 可选：按百万 Token 计价的单价（美元），用于协作组织 VPTD 记分卡；不填则只统计 Token，不虚构美元成本。
	PriceInPerM  float64 `json:"priceInPerM,omitempty"`
	PriceOutPerM float64 `json:"priceOutPerM,omitempty"`
}

type MCPTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

type MCPServer struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Transport string    `json:"transport"` // http / stdio
	URL       string    `json:"url,omitempty"`
	Command   string    `json:"command,omitempty"`
	Args      []string  `json:"args,omitempty"`
	Tools     []MCPTool `json:"tools,omitempty"`
	Status    string    `json:"status"` // configured / connected / error
	LastProbe string    `json:"lastProbe,omitempty"`
	LastError string    `json:"lastError,omitempty"`
	CreatedAt string    `json:"createdAt"`
}

type PlatformAgent struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Role         string   `json:"role,omitempty"`
	SystemPrompt string   `json:"systemPrompt"`
	ProviderID   string   `json:"providerId"`
	Model        string   `json:"model,omitempty"`
	AllowedTools []string `json:"allowedTools,omitempty"` // 空 = 仅内置委托；["*"] = 全部 MCP/委托工具
	CanDelegate  bool     `json:"canDelegate"`
	CreatedAt    string   `json:"createdAt"`
}

type ChainStep struct {
	ID         string                 `json:"id"`
	Type       string                 `json:"type"` // prompt / agent / mcp
	Prompt     string                 `json:"prompt,omitempty"`
	ProviderID string                 `json:"providerId,omitempty"`
	Model      string                 `json:"model,omitempty"`
	AgentID    string                 `json:"agentId,omitempty"`
	ServerID   string                 `json:"serverId,omitempty"`
	Tool       string                 `json:"tool,omitempty"`
	Args       map[string]interface{} `json:"args,omitempty"`
}

type Chain struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Steps       []ChainStep `json:"steps"`
	CreatedAt   string      `json:"createdAt"`
}

type ChatMessage struct {
	ID         string     `json:"id"`
	SessionID  string     `json:"sessionId"`
	AgentID    string     `json:"agentId,omitempty"`
	Role       string     `json:"role"` // user / assistant / tool / system
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"toolCalls,omitempty"`
	ToolCallID string     `json:"toolCallId,omitempty"`
	Name       string     `json:"name,omitempty"`
	At         string     `json:"at"`
}

type ChainRun struct {
	ID      string                   `json:"id"`
	ChainID string                   `json:"chainId"`
	Input   string                   `json:"input"`
	Output  string                   `json:"output"`
	Steps   []map[string]interface{} `json:"steps"`
	OK      bool                     `json:"ok"`
	Error   string                   `json:"error,omitempty"`
	At      string                   `json:"at"`
}

type PlatformState struct {
	Models    []ModelProvider          `json:"models"`
	Servers   []MCPServer              `json:"servers"`
	Agents    []PlatformAgent          `json:"agents"`
	Chains    []Chain                  `json:"chains"`
	Chats     map[string][]ChatMessage `json:"chats"`
	ChainRuns []ChainRun               `json:"chainRuns,omitempty"`

	// 与 TSG 网关的密钥绑定（密钥加密落盘，仅展示末 4 位）。
	GatewayURL       string `json:"gatewayUrl,omitempty"`
	GatewayKeySealed string `json:"gatewayKeySealed,omitempty"`
	GatewayKeyMasked string `json:"gatewayKeyMasked,omitempty"`
	GatewayStatus    string `json:"gatewayStatus,omitempty"`
	GatewayLastProbe string `json:"gatewayLastProbe,omitempty"`
	GatewayLastError string `json:"gatewayLastError,omitempty"`

	// v0.7.0 当前助手直连登记（由助手通过 MCP / CLI 实际调用后登记；不是模型 API Key）。
	AssistantLink *AssistantLink `json:"assistantLink,omitempty"`
}

// Platform 线程安全地管理平台层状态。
type Platform struct {
	mu    sync.RWMutex
	path  string
	box   *secretBox
	state PlatformState
}

func NewPlatform(dataDir string) (*Platform, error) {
	box, err := loadOrCreateSecretBox(dataDir)
	if err != nil {
		return nil, err
	}
	p := &Platform{path: filepath.Join(dataDir, "platform.json"), box: box}
	p.state.Chats = map[string][]ChatMessage{}
	if b, err := os.ReadFile(p.path); err == nil && len(b) > 0 {
		_ = json.Unmarshal(b, &p.state)
		if p.state.Chats == nil {
			p.state.Chats = map[string][]ChatMessage{}
		}
	}
	return p, nil
}

func (p *Platform) persistLocked() error {
	b, err := json.MarshalIndent(p.state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0o700); err != nil {
		return err
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.path)
}

func (p *Platform) Snapshot() PlatformState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	b, _ := json.Marshal(p.state)
	var out PlatformState
	_ = json.Unmarshal(b, &out)
	// 密文不返回给前端。
	for i := range out.Models {
		out.Models[i].KeySealed = ""
	}
	return out
}

func (p *Platform) getModel(id string) (ModelProvider, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, m := range p.state.Models {
		if m.ID == id {
			return m, true
		}
	}
	return ModelProvider{}, false
}

func (p *Platform) getServer(id string) (MCPServer, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, s := range p.state.Servers {
		if s.ID == id {
			return s, true
		}
	}
	return MCPServer{}, false
}

func (p *Platform) getAgent(id string) (PlatformAgent, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, a := range p.state.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return PlatformAgent{}, false
}

func (p *Platform) getChain(id string) (Chain, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, c := range p.state.Chains {
		if c.ID == id {
			return c, true
		}
	}
	return Chain{}, false
}

func (p *Platform) decryptModelKey(m ModelProvider) (string, error) {
	return p.box.open(m.KeySealed)
}

// findTool 按 "serverID.tool" 或裸工具名定位 MCP 工具。
func (p *Platform) findTool(name string) (MCPServer, MCPTool, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var servers []MCPServer
	for _, s := range p.state.Servers {
		servers = append(servers, s)
	}
	if i := indexByte(name, '.'); i > 0 {
		sid, tn := name[:i], name[i+1:]
		for _, s := range servers {
			if s.ID != sid && s.Name != sid {
				continue
			}
			for _, t := range s.Tools {
				if t.Name == tn {
					return s, t, nil
				}
			}
			return s, MCPTool{Name: tn}, nil
		}
	}
	for _, s := range servers {
		for _, t := range s.Tools {
			if t.Name == name {
				return s, t, nil
			}
		}
	}
	return MCPServer{}, MCPTool{}, errors.New("未找到 MCP 工具: " + name)
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func nowStamp() string { return time.Now().Format(time.RFC3339) }
