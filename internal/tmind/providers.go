package tmind

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ToolCall 兼容 OpenAI Chat Completions 的 tool_calls 结构。
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type LLMMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

type LLMTool struct {
	Type     string      `json:"type"`
	Function LLMToolFunc `json:"function"`
}

type LLMToolFunc struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
}

type ModelReply struct {
	Content   string                   `json:"content"`
	ToolCalls []ToolCall               `json:"toolCalls,omitempty"`
	Usage     map[string]interface{}   `json:"usage,omitempty"`
	RawModel  string                   `json:"model,omitempty"`
	Steps     []map[string]interface{} `json:"-"`
}

var modelHTTP = &http.Client{Timeout: 90 * time.Second}

func normalizeModelKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "openai", "openai-compatible", "compatible":
		return "openai"
	case "anthropic", "claude":
		return "anthropic"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func providerEndpoint(base, suffix string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(b, suffix) {
		return b
	}
	return b + suffix
}

// probeProvider 用 GET /models 检查连通性与密钥有效性。
func probeProvider(ctx context.Context, p ModelProvider, apiKey string) (int, error) {
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		return 0, errors.New("baseUrl 不能为空")
	}
	url := base + "/models"
	if normalizeModelKind(p.Kind) == "anthropic" {
		url = base + "/models"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if normalizeModelKind(p.Kind) == "anthropic" {
		req.Header.Set("x-api-key", apiKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := modelHTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippetText(string(body), 180))
	}
	return resp.StatusCode, nil
}

// callModel 调用已配置的模型（OpenAI 兼容带工具调用；Anthropic 走基础 Messages 文本接口）。
func callModel(ctx context.Context, p ModelProvider, apiKey, model string, msgs []LLMMessage, tools []LLMTool) (*ModelReply, error) {
	if model == "" {
		model = p.Model
	}
	if model == "" {
		return nil, errors.New("未指定模型名称")
	}
	if strings.TrimSpace(p.BaseURL) == "" {
		return nil, errors.New("模型提供商缺少 baseUrl")
	}
	if normalizeModelKind(p.Kind) == "anthropic" {
		return callAnthropic(ctx, p, apiKey, model, msgs)
	}
	if normalizeModelKind(p.Kind) != "openai" {
		return nil, fmt.Errorf("不支持的模型提供商类型: %s", p.Kind)
	}
	payload := map[string]interface{}{
		"model":       model,
		"messages":    msgs,
		"temperature": 0.2,
	}
	if len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}
	b, _ := json.Marshal(payload)
	url := providerEndpoint(p.BaseURL, "/chat/completions")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := modelHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("模型请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("模型返回 HTTP %d: %s", resp.StatusCode, snippetText(string(body), 300))
	}
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Role      string     `json:"role"`
				Content   string     `json:"content"`
				ToolCalls []ToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage map[string]interface{} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("模型响应不是合法 JSON: %w", err)
	}
	if len(out.Choices) == 0 {
		return nil, errors.New("模型响应缺少 choices")
	}
	msg := out.Choices[0].Message
	return &ModelReply{Content: msg.Content, ToolCalls: msg.ToolCalls, Usage: out.Usage, RawModel: out.Model}, nil
}

func callAnthropic(ctx context.Context, p ModelProvider, apiKey, model string, msgs []LLMMessage) (*ModelReply, error) {
	var system []string
	conv := make([]map[string]string, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case "system":
			system = append(system, m.Content)
		case "assistant", "user":
			conv = append(conv, map[string]string{"role": m.Role, "content": m.Content})
		}
	}
	if len(conv) == 0 {
		conv = append(conv, map[string]string{"role": "user", "content": ""})
	}
	payload := map[string]interface{}{"model": model, "max_tokens": 2048, "messages": conv}
	if len(system) > 0 {
		payload["system"] = strings.Join(system, "\n\n")
	}
	b, _ := json.Marshal(payload)
	url := providerEndpoint(p.BaseURL, "/messages")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := modelHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("模型请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("模型返回 HTTP %d: %s", resp.StatusCode, snippetText(string(body), 300))
	}
	var out struct {
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage map[string]interface{} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("模型响应不是合法 JSON: %w", err)
	}
	var sb strings.Builder
	for _, c := range out.Content {
		if c.Type == "text" {
			sb.WriteString(c.Text)
		}
	}
	return &ModelReply{Content: sb.String(), Usage: out.Usage, RawModel: out.Model}, nil
}

func snippetText(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
