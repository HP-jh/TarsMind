package tmind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// 智能体执行引擎：真实模型调用 + MCP 工具循环 + 智能体间委托 + 链路编排。

type ctxKey string

const delegateDepthKey ctxKey = "tm_delegate_depth"
const optimizeRoundsKey ctxKey = "tm_optimize_rounds"

type AgentRunResult struct {
	AgentID   string                   `json:"agentId"`
	SessionID string                   `json:"sessionId"`
	Reply     string                   `json:"reply"`
	Steps     []map[string]interface{} `json:"steps,omitempty"`
	Usage     map[string]interface{}   `json:"usage,omitempty"`
}

type toolBinding struct {
	CallName string
	Server   MCPServer
	Tool     MCPTool
	Builtin  string // 非空表示 TarsMind 内置工具（tm.context / tm.fetch_url / tm.list_nodes / tm.doc.read）
}

func sanitizeToolName(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	out := sb.String()
	if len(out) > 64 {
		out = out[:64]
	}
	if out == "" {
		out = "tool"
	}
	return out
}

func toolAllowed(a PlatformAgent, srv MCPServer, tool MCPTool) bool {
	for _, rule := range a.AllowedTools {
		rule = strings.TrimSpace(rule)
		switch rule {
		case "*", srv.ID, srv.Name, tool.Name, srv.ID + "." + tool.Name, srv.Name + "." + tool.Name:
			return true
		}
	}
	return false
}

// accumulateUsage 累加一次智能体运行中多轮模型调用的 Token 用量，
// 避免工具循环只保留最后一轮 usage 导致成本与 VPTD 记分被低估。
func accumulateUsage(dst *map[string]interface{}, src map[string]interface{}) {
	if len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = map[string]interface{}{}
	}
	for _, key := range []string{"prompt_tokens", "completion_tokens", "total_tokens", "input_tokens", "output_tokens"} {
		v, ok := src[key]
		if !ok {
			continue
		}
		num := numericUsage(v)
		if num == 0 {
			continue
		}
		prev := numericUsage((*dst)[key])
		(*dst)[key] = prev + num
	}
	for k, v := range src {
		if _, exists := (*dst)[k]; !exists {
			(*dst)[k] = v
		}
	}
}

func numericUsage(v interface{}) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

// agentTools 构造本次对话可用的工具清单与绑定表。
func (s *Server) agentTools(a PlatformAgent, projectID string) ([]LLMTool, map[string]toolBinding) {
	var specs []LLMTool
	bindings := map[string]toolBinding{}
	used := map[string]int{}
	if a.CanDelegate {
		specs = append(specs, LLMTool{Type: "function", Function: LLMToolFunc{
			Name:        "agent_delegate",
			Description: "把子任务委托给另一个已配置的智能体，并返回它的回复。",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"agentId": map[string]interface{}{"type": "string", "description": "目标智能体 ID"},
					"prompt":  map[string]interface{}{"type": "string", "description": "给目标智能体的完整任务说明"},
				},
				"required": []string{"agentId", "prompt"},
			},
		}})
	}
	if projectID != "" {
		for _, bt := range builtinToolDefs() {
			if !builtinToolAllowed(a, bt.Name) {
				continue
			}
			base := sanitizeToolName(bt.Name)
			name := base
			used[base]++
			if used[base] > 1 {
				name = sanitizeToolName(fmt.Sprintf("%s_%d", base, used[base]))
			}
			specs = append(specs, LLMTool{Type: "function", Function: LLMToolFunc{
				Name: name, Description: bt.Description, Parameters: bt.Parameters,
			}})
			bindings[name] = toolBinding{CallName: name, Builtin: bt.Name}
		}
	}
	st := s.Platform.Snapshot()
	for _, srv := range st.Servers {
		for _, t := range srv.Tools {
			if !toolAllowed(a, srv, t) {
				continue
			}
			base := sanitizeToolName(srv.Name + "__" + t.Name)
			name := base
			used[base]++
			if used[base] > 1 {
				name = sanitizeToolName(fmt.Sprintf("%s_%d", base, used[base]))
			}
			params := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
			if len(t.InputSchema) > 0 {
				var schema map[string]interface{}
				if json.Unmarshal(t.InputSchema, &schema) == nil && schema != nil {
					params = schema
				}
			}
			specs = append(specs, LLMTool{Type: "function", Function: LLMToolFunc{
				Name: name, Description: t.Description, Parameters: params,
			}})
			bindings[name] = toolBinding{CallName: name, Server: srv, Tool: t}
		}
	}
	return specs, bindings
}

func (s *Server) resolveProviderAndKey(providerID, modelOverride string) (ModelProvider, string, string, error) {
	p, ok := s.Platform.getModel(providerID)
	if !ok {
		return ModelProvider{}, "", "", errors.New("模型提供商不存在: " + providerID)
	}
	key, err := s.Platform.decryptModelKey(p)
	if err != nil {
		return ModelProvider{}, "", "", err
	}
	model := modelOverride
	if model == "" {
		model = p.Model
	}
	if model == "" {
		return ModelProvider{}, "", "", errors.New("没有可用模型名称")
	}
	return p, key, model, nil
}

// runAgent 执行一次智能体对话（带工具循环与会话记忆）。
func (s *Server) runAgent(ctx context.Context, ident Identity, agentID, sessionID, prompt string) (*AgentRunResult, error) {
	a, ok := s.Platform.getAgent(agentID)
	if !ok {
		return nil, errors.New("智能体不存在: " + agentID)
	}
	return s.runAgentSpec(ctx, ident, a, sessionID, prompt, "")
}

// runAgentSpec 是智能体执行的通用入口；projectID 非空时注入 tm.* 项目上下文/抓取/节点工具。
func (s *Server) runAgentSpec(ctx context.Context, ident Identity, a PlatformAgent, sessionID, prompt, projectID string) (*AgentRunResult, error) {
	if strings.TrimSpace(prompt) == "" {
		return nil, errors.New("prompt 不能为空")
	}
	if sessionID == "" {
		sessionID = randID("sess", 8)
	}
	// 节点可覆盖模型提供商与模型名。
	if a.ProviderID == "" {
		return nil, errors.New("智能体未配置模型提供商")
	}
	p, key, model, err := s.resolveProviderAndKey(a.ProviderID, a.Model)
	if err != nil {
		return nil, err
	}
	toolSpecs, bindings := s.agentTools(a, projectID)

	// 取最近历史（不含工具中间消息）。
	s.Platform.mu.Lock()
	historyAll := s.Platform.state.Chats[sessionID]
	s.Platform.mu.Unlock()
	msgs := []LLMMessage{{Role: "system", Content: a.SystemPrompt}}
	if strings.TrimSpace(a.SystemPrompt) == "" {
		msgs[0].Content = "你是 TarsMind 中的智能体，请用简洁、可执行的方式回答。"
	}
	start := len(historyAll) - 24
	if start < 0 {
		start = 0
	}
	for _, m := range historyAll[start:] {
		if m.Role == "user" || m.Role == "assistant" {
			msgs = append(msgs, LLMMessage{Role: m.Role, Content: m.Content})
		}
	}
	msgs = append(msgs, LLMMessage{Role: "user", Content: prompt})

	result := &AgentRunResult{AgentID: a.ID, SessionID: sessionID}
	var final string
	maxRounds := 6
	if n, _ := ctx.Value(optimizeRoundsKey).(int); n > maxRounds {
		maxRounds = n
	}
	for round := 0; round < maxRounds; round++ {
		reply, err := callModel(ctx, p, key, model, msgs, toolSpecs)
		if err != nil {
			s.Store.Audit(ident, "agent.chat", a.ID, "model error: "+snippetText(err.Error(), 120), false)
			return nil, err
		}
		accumulateUsage(&result.Usage, reply.Usage)
		if len(reply.ToolCalls) == 0 {
			final = reply.Content
			break
		}
		result.Steps = append(result.Steps, map[string]interface{}{
			"type": "model", "round": round + 1, "content": reply.Content, "toolCalls": reply.ToolCalls,
		})
		msgs = append(msgs, LLMMessage{Role: "assistant", Content: reply.Content, ToolCalls: reply.ToolCalls})
		for _, tc := range reply.ToolCalls {
			out, ok := s.execToolCall(ctx, ident, a, tc, bindings, projectID)
			entry := map[string]interface{}{"type": "tool", "name": tc.Function.Name, "ok": ok, "output": snippetText(out, 600)}
			result.Steps = append(result.Steps, entry)
			content := out
			if len(content) > 16000 {
				content = content[:16000] + "\n…[已截断]"
			}
			msgs = append(msgs, LLMMessage{Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: content})
		}
	}
	if final == "" && len(result.Steps) > 0 {
		// 达到工具轮次上限时，要求模型直接总结。
		msgs = append(msgs, LLMMessage{Role: "user", Content: "请基于以上工具结果直接给出最终答复，不要再调用工具。"})
		reply, err := callModel(ctx, p, key, model, msgs, nil)
		if err != nil {
			return nil, err
		}
		accumulateUsage(&result.Usage, reply.Usage)
		final = reply.Content
	}
	if final == "" {
		final = "（模型未返回文本内容）"
	}
	result.Reply = final

	s.Platform.mu.Lock()
	chat := s.Platform.state.Chats[sessionID]
	chat = append(chat,
		ChatMessage{ID: randID("msg", 8), SessionID: sessionID, AgentID: a.ID, Role: "user", Content: prompt, At: nowStamp()},
		ChatMessage{ID: randID("msg", 8), SessionID: sessionID, AgentID: a.ID, Role: "assistant", Content: final, At: nowStamp()},
	)
	if len(chat) > 100 {
		chat = chat[len(chat)-100:]
	}
	s.Platform.state.Chats[sessionID] = chat
	_ = s.Platform.persistLocked()
	s.Platform.mu.Unlock()
	s.Store.Audit(ident, "agent.chat", a.ID, "session="+sessionID+" model="+model+" tools_used="+fmt.Sprint(len(result.Steps)), true)
	return result, nil
}

func (s *Server) execToolCall(ctx context.Context, ident Identity, a PlatformAgent, tc ToolCall, bindings map[string]toolBinding, projectID string) (string, bool) {
	if tc.Function.Name == "agent_delegate" {
		var in struct {
			AgentID string `json:"agentId"`
			Prompt  string `json:"prompt"`
		}
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &in); err != nil {
			return "参数 JSON 解析失败: " + err.Error(), false
		}
		if in.AgentID == a.ID {
			return "不能把任务委托给自身", false
		}
		depth, _ := ctx.Value(delegateDepthKey).(int)
		if depth >= 2 {
			return "委托层级已达上限（2 层）", false
		}
		subAgent, ok := s.Platform.getAgent(in.AgentID)
		if !ok {
			return "委托失败: 智能体不存在: " + in.AgentID, false
		}
		subCtx := context.WithValue(ctx, delegateDepthKey, depth+1)
		sub, err := s.runAgentSpec(subCtx, ident, subAgent, "", in.Prompt, projectID)
		if err != nil {
			return "委托失败: " + err.Error(), false
		}
		return sub.Reply, true
	}
	b, ok := bindings[tc.Function.Name]
	if !ok {
		return "工具不可用或不在白名单: " + tc.Function.Name, false
	}
	var args map[string]interface{}
	if strings.TrimSpace(tc.Function.Arguments) != "" {
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			return "工具参数 JSON 解析失败: " + err.Error(), false
		}
	}
	if b.Builtin != "" {
		out, err := s.execBuiltinTool(ctx, ident, projectID, b.Builtin, args)
		if err != nil {
			return out + "\n工具错误: " + err.Error(), false
		}
		return out, true
	}
	out, err := callMCPTool(ctx, b.Server, b.Tool.Name, args)
	if err != nil {
		return out + "\n工具错误: " + err.Error(), false
	}
	return out, true
}

var chainVarRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`)

func renderChainText(tpl string, vars map[string]string) string {
	return chainVarRe.ReplaceAllStringFunc(tpl, func(m string) string {
		key := strings.TrimSpace(chainVarRe.FindStringSubmatch(m)[1])
		if v, ok := vars[key]; ok {
			return v
		}
		return m
	})
}

func renderChainValue(v interface{}, vars map[string]string) interface{} {
	switch x := v.(type) {
	case string:
		return renderChainText(x, vars)
	case map[string]interface{}:
		out := map[string]interface{}{}
		for k, val := range x {
			out[k] = renderChainValue(val, vars)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, val := range x {
			out[i] = renderChainValue(val, vars)
		}
		return out
	default:
		return v
	}
}

// runChain 顺序执行链路步骤：prompt（模型）/ agent（智能体，含工具）/ mcp（MCP 工具）。
func (s *Server) runChain(ctx context.Context, ident Identity, chainID, input string) (*ChainRun, error) {
	c, ok := s.Platform.getChain(chainID)
	if !ok {
		return nil, errors.New("链路不存在: " + chainID)
	}
	if len(c.Steps) == 0 {
		return nil, errors.New("链路没有步骤")
	}
	run := &ChainRun{ID: randID("run", 8), ChainID: c.ID, Input: input, At: nowStamp()}
	vars := map[string]string{"input": input}
	fail := func(msg string) (*ChainRun, error) {
		run.OK = false
		run.Error = msg
		s.saveChainRun(run)
		s.Store.Audit(ident, "chain.run", c.ID, "run="+run.ID+" error="+snippetText(msg, 100), false)
		return run, nil
	}
	for i, st := range c.Steps {
		stepID := st.ID
		if stepID == "" {
			stepID = fmt.Sprintf("step%d", i+1)
		}
		entry := map[string]interface{}{"id": stepID, "type": st.Type}
		var output string
		var err error
		switch st.Type {
		case "prompt":
			prov, key, model, e := s.resolveProviderAndKey(st.ProviderID, st.Model)
			if e != nil {
				return fail(stepID + ": " + e.Error())
			}
			prompt := renderChainText(st.Prompt, vars)
			reply, e := callModel(ctx, prov, key, model, []LLMMessage{
				{Role: "system", Content: "你是 TarsMind 工作流步骤执行器。只输出该步骤要求的结果。"},
				{Role: "user", Content: prompt},
			}, nil)
			if e != nil {
				err = e
			} else {
				output = reply.Content
			}
		case "agent":
			prompt := renderChainText(st.Prompt, vars)
			if strings.TrimSpace(prompt) == "" {
				prompt = vars["input"]
			}
			res, e := s.runAgent(ctx, ident, st.AgentID, fmt.Sprintf("chain:%s:%s", run.ID, stepID), prompt)
			if e != nil {
				err = e
			} else {
				output = res.Reply
			}
		case "mcp":
			srv, ok := s.Platform.getServer(st.ServerID)
			if !ok {
				return fail(stepID + ": MCP 服务器不存在: " + st.ServerID)
			}
			args := map[string]interface{}{}
			if st.Args != nil {
				args = renderChainValue(st.Args, vars).(map[string]interface{})
			}
			output, err = callMCPTool(ctx, srv, st.Tool, args)
		default:
			return fail(stepID + ": 不支持的步骤类型 " + st.Type)
		}
		if err != nil {
			return fail(stepID + ": " + err.Error())
		}
		entry["output"] = output
		run.Steps = append(run.Steps, entry)
		vars[stepID] = output
		vars["steps."+stepID] = output
		vars["steps."+stepID+".output"] = output
		run.Output = output
	}
	run.OK = true
	s.saveChainRun(run)
	s.Store.Audit(ident, "chain.run", c.ID, "run="+run.ID+" steps="+fmt.Sprint(len(run.Steps)), true)
	return run, nil
}

func (s *Server) saveChainRun(run *ChainRun) {
	s.Platform.mu.Lock()
	defer s.Platform.mu.Unlock()
	s.Platform.state.ChainRuns = append(s.Platform.state.ChainRuns, *run)
	if len(s.Platform.state.ChainRuns) > 50 {
		s.Platform.state.ChainRuns = s.Platform.state.ChainRuns[len(s.Platform.state.ChainRuns)-50:]
	}
	_ = s.Platform.persistLocked()
}
