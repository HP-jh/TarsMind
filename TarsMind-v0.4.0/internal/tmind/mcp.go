package tmind

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// MCP Host：以 JSON-RPC 2.0 连接外部 MCP 服务器（Streamable HTTP / stdio）。
// 只依赖 Go 标准库；stdio 采用逐行分隔 JSON（MCP stdio 传输规范）。

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

var mcpHTTP = &http.Client{Timeout: 30 * time.Second}

func mcpInitializeParams() map[string]interface{} {
	return map[string]interface{}{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]interface{}{},
		"clientInfo":      map[string]interface{}{"name": "tarsmind", "version": Version},
	}
}

func parseRPCPayload(body []byte, contentType string) (*rpcEnvelope, error) {
	trimmed := bytes.TrimSpace(body)
	if strings.Contains(contentType, "text/event-stream") || bytes.HasPrefix(trimmed, []byte("event:")) || bytes.HasPrefix(trimmed, []byte("data:")) {
		for _, line := range strings.Split(string(trimmed), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "data:") {
				data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if data == "" || data == "[DONE]" {
					continue
				}
				var env rpcEnvelope
				if json.Unmarshal([]byte(data), &env) == nil && (env.Result != nil || env.Error != nil) {
					return &env, nil
				}
			}
		}
		return nil, errors.New("SSE 响应中没有有效 JSON-RPC 结果")
	}
	var env rpcEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, fmt.Errorf("MCP 响应不是合法 JSON: %w", err)
	}
	return &env, nil
}

func mcpHTTPPost(ctx context.Context, srv MCPServer, payload map[string]interface{}, sessionID string) (*rpcEnvelope, string, error) {
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, bytes.NewReader(b))
	if err != nil {
		return nil, sessionID, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	resp, err := mcpHTTP.Do(req)
	if err != nil {
		return nil, sessionID, err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		sessionID = sid
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return nil, sessionID, fmt.Errorf("MCP HTTP %d: %s", resp.StatusCode, snippetText(string(body), 200))
	}
	if _, hasID := payload["id"]; !hasID {
		return nil, sessionID, nil
	}
	env, err := parseRPCPayload(body, resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, sessionID, err
	}
	if env.Error != nil {
		return env, sessionID, fmt.Errorf("MCP 错误 %d: %s", env.Error.Code, env.Error.Message)
	}
	return env, sessionID, nil
}

// MCP 工具列表响应。
type mcpToolsResult struct {
	Tools []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
	} `json:"tools"`
}

// MCP 工具调用响应。
type mcpCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func (r mcpCallResult) text() string {
	var parts []string
	for _, c := range r.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	if len(parts) == 0 {
		b, _ := json.Marshal(r)
		return string(b)
	}
	return strings.Join(parts, "\n")
}

func rpcResult(env *rpcEnvelope, out interface{}) error {
	if env == nil {
		return errors.New("MCP 返回空响应")
	}
	if env.Error != nil {
		return fmt.Errorf("MCP 错误 %d: %s", env.Error.Code, env.Error.Message)
	}
	if len(env.Result) == 0 {
		return errors.New("MCP 响应缺少 result")
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(env.Result, out)
}

func discoverHTTP(ctx context.Context, srv MCPServer) ([]MCPTool, error) {
	initEnv, sid, err := mcpHTTPPost(ctx, srv, map[string]interface{}{
		"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": mcpInitializeParams(),
	}, "")
	if err != nil {
		return nil, err
	}
	var initRes map[string]interface{}
	if err := rpcResult(initEnv, &initRes); err != nil {
		return nil, err
	}
	if _, _, err := mcpHTTPPost(ctx, srv, map[string]interface{}{"jsonrpc": "2.0", "method": "notifications/initialized"}, sid); err != nil {
		return nil, err
	}
	listEnv, _, err := mcpHTTPPost(ctx, srv, map[string]interface{}{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]interface{}{}}, sid)
	if err != nil {
		return nil, err
	}
	var res mcpToolsResult
	if err := rpcResult(listEnv, &res); err != nil {
		return nil, err
	}
	return convertMCPTools(res), nil
}

func callHTTP(ctx context.Context, srv MCPServer, tool string, args map[string]interface{}) (string, error) {
	initEnv, sid, err := mcpHTTPPost(ctx, srv, map[string]interface{}{
		"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": mcpInitializeParams(),
	}, "")
	if err != nil {
		return "", err
	}
	if err := rpcResult(initEnv, nil); err != nil {
		return "", err
	}
	if _, _, err := mcpHTTPPost(ctx, srv, map[string]interface{}{"jsonrpc": "2.0", "method": "notifications/initialized"}, sid); err != nil {
		return "", err
	}
	callEnv, _, err := mcpHTTPPost(ctx, srv, map[string]interface{}{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]interface{}{"name": tool, "arguments": args},
	}, sid)
	if err != nil {
		return "", err
	}
	var res mcpCallResult
	if err := rpcResult(callEnv, &res); err != nil {
		return "", err
	}
	if res.IsError {
		return res.text(), errors.New(res.text())
	}
	return res.text(), nil
}

func convertMCPTools(res mcpToolsResult) []MCPTool {
	tools := make([]MCPTool, 0, len(res.Tools))
	for _, t := range res.Tools {
		if t.Name == "" {
			continue
		}
		tools = append(tools, MCPTool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
	}
	return tools
}

// stdioSession 启动子进程，按顺序发送 requests（以及中间的 initialized 通知），返回最后一次响应。
func stdioRPC(ctx context.Context, srv MCPServer, method string, params interface{}) (*rpcEnvelope, error) {
	if strings.TrimSpace(srv.Command) == "" {
		return nil, errors.New("stdio MCP 服务器缺少 command")
	}
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, srv.Command, srv.Args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderrBuf, max: 4096}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 stdio MCP 失败: %w", err)
	}
	defer func() {
		_ = stdin.Close()
		cancel()
		_ = cmd.Wait()
	}()
	reader := bufio.NewReaderSize(stdout, 1<<20)
	write := func(v interface{}) error {
		b, _ := json.Marshal(v)
		_, err := stdin.Write(append(b, '\n'))
		return err
	}
	readResp := func() (*rpcEnvelope, error) {
		type res struct {
			env *rpcEnvelope
			err error
		}
		ch := make(chan res, 1)
		go func() {
			for {
				line, err := reader.ReadBytes('\n')
				if len(line) > 0 {
					var env rpcEnvelope
					if json.Unmarshal(bytes.TrimSpace(line), &env) == nil && (env.Result != nil || env.Error != nil) {
						ch <- res{&env, nil}
						return
					}
				}
				if err != nil {
					ch <- res{nil, fmt.Errorf("读取 stdio MCP 响应失败: %w %s", err, snippetText(stderrBuf.String(), 160))}
					return
				}
			}
		}()
		select {
		case r := <-ch:
			return r.env, r.err
		case <-runCtx.Done():
			return nil, errors.New("stdio MCP 响应超时")
		}
	}
	if err := write(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": mcpInitializeParams()}); err != nil {
		return nil, err
	}
	if env, err := readResp(); err != nil {
		return nil, err
	} else if env.Error != nil {
		return env, fmt.Errorf("MCP 错误 %d: %s", env.Error.Code, env.Error.Message)
	}
	if err := write(map[string]interface{}{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		return nil, err
	}
	if err := write(map[string]interface{}{"jsonrpc": "2.0", "id": 2, "method": method, "params": params}); err != nil {
		return nil, err
	}
	return readResp()
}

func discoverStdio(ctx context.Context, srv MCPServer) ([]MCPTool, error) {
	env, err := stdioRPC(ctx, srv, "tools/list", map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	var res mcpToolsResult
	if err := rpcResult(env, &res); err != nil {
		return nil, err
	}
	return convertMCPTools(res), nil
}

func callStdio(ctx context.Context, srv MCPServer, tool string, args map[string]interface{}) (string, error) {
	env, err := stdioRPC(ctx, srv, "tools/call", map[string]interface{}{"name": tool, "arguments": args})
	if err != nil {
		return "", err
	}
	var res mcpCallResult
	if err := rpcResult(env, &res); err != nil {
		return "", err
	}
	if res.IsError {
		return res.text(), errors.New(res.text())
	}
	return res.text(), nil
}

type limitedWriter struct {
	w   io.Writer
	max int
	n   int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n >= l.max {
		return len(p), nil
	}
	rem := l.max - l.n
	if len(p) > rem {
		p = p[:rem]
	}
	n, err := l.w.Write(p)
	l.n += n
	return len(p), err
}

// discoverMCPServer 连接 MCP 服务器并刷新工具清单。
func discoverMCPServer(ctx context.Context, srv *MCPServer) error {
	var tools []MCPTool
	var err error
	switch srv.Transport {
	case "http":
		if strings.TrimSpace(srv.URL) == "" {
			err = errors.New("HTTP MCP 服务器缺少 url")
		} else {
			tools, err = discoverHTTP(ctx, *srv)
		}
	case "stdio":
		tools, err = discoverStdio(ctx, *srv)
	default:
		err = fmt.Errorf("不支持的 MCP 传输方式: %s", srv.Transport)
	}
	srv.LastProbe = nowStamp()
	if err != nil {
		srv.Status = "error"
		srv.LastError = err.Error()
		return err
	}
	srv.Tools = tools
	srv.Status = "connected"
	srv.LastError = ""
	return nil
}

func callMCPTool(ctx context.Context, srv MCPServer, tool string, args map[string]interface{}) (string, error) {
	if args == nil {
		args = map[string]interface{}{}
	}
	switch srv.Transport {
	case "http":
		return callHTTP(ctx, srv, tool, args)
	case "stdio":
		return callStdio(ctx, srv, tool, args)
	default:
		return "", fmt.Errorf("不支持的 MCP 传输方式: %s", srv.Transport)
	}
}
