package tmind

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// openclaw.go —— v0.7.0 OpenClaw 本机自动发现、配置分析、安装与双向连接。
// 只读取并汇总非敏感信息（不返回 token / password / headers / env 值），写入配置前先备份。

const DefaultOpenClawPort = 18789

type OpenClawMCPServerInfo struct {
	Name      string `json:"name"`
	Transport string `json:"transport"` // http / stdio
	Enabled   bool   `json:"enabled"`
	URL       string `json:"url,omitempty"`
	Command   string `json:"command,omitempty"`
}

type OpenClawAnalysis struct {
	Installed          bool                    `json:"installed"`
	BinaryPath         string                  `json:"binaryPath,omitempty"`
	Version            string                  `json:"version,omitempty"`
	ConfigPath         string                  `json:"configPath,omitempty"`
	ConfigFound        bool                    `json:"configFound"`
	ConfigValid        bool                    `json:"configValid"`
	ConfigError        string                  `json:"configError,omitempty"`
	GatewayURL         string                  `json:"gatewayUrl,omitempty"`
	Port               int                     `json:"port,omitempty"`
	Bind               string                  `json:"bind,omitempty"`
	Mode               string                  `json:"mode,omitempty"`
	GatewayReachable   bool                    `json:"gatewayReachable"`
	GatewayProbe       string                  `json:"gatewayProbe,omitempty"`
	AuthMode           string                  `json:"authMode,omitempty"`
	AuthConfigured     bool                    `json:"authConfigured"`
	AuthUsesSecretRef  bool                    `json:"authUsesSecretRef,omitempty"`
	ChatCompletionsOn  bool                    `json:"chatCompletionsEnabled"`
	ModelPrimary       string                  `json:"modelPrimary,omitempty"`
	ProviderNames      []string                `json:"providerNames,omitempty"`
	ChannelNames       []string                `json:"channelNames,omitempty"`
	AgentIDs           []string                `json:"agentIds,omitempty"`
	MCPServers         []OpenClawMCPServerInfo `json:"mcpServers,omitempty"`
	SkillCount         int                     `json:"skillCount"`
	PluginCount        int                     `json:"pluginCount"`
	TarsMindLinked     bool                    `json:"tarsMindLinked"`
	TarsMindEntry      *OpenClawMCPServerInfo  `json:"tarsMindEntry,omitempty"`
	MCPBridgeSupported bool                    `json:"mcpBridgeSupported"`
	NodeVersion        string                  `json:"nodeVersion,omitempty"`
	NpmAvailable       bool                    `json:"npmAvailable"`
	NpmVersion         string                  `json:"npmVersion,omitempty"`
	InstallHint        string                  `json:"installHint,omitempty"`
	Warnings           []string                `json:"warnings,omitempty"`
	AnalyzedAt         string                  `json:"analyzedAt"`
}

type openclawEnv struct {
	HomeDir    string
	ConfigPath string // 测试注入：强制使用该路径
	LookPath   func(string) (string, error)
	HTTPClient *http.Client
	SkipCmd    bool // 测试时跳过执行外部命令
	SkipProbe  bool
}

func asMap(v interface{}) map[string]interface{} {
	if m, ok := v.(map[string]interface{}); ok {
		return m
	}
	return nil
}

func asString(v interface{}) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func asNumber(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func asSlice(v interface{}) []interface{} {
	if a, ok := v.([]interface{}); ok {
		return a
	}
	return nil
}

func openclawSortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// stripJSON5 把 OpenClaw 常用的 JSON5 配置（注释 / 尾逗号 / 无引号键 / 单引号字符串）转为标准 JSON。
func json5ToJSON(src []byte) ([]byte, error) {
	s := strings.TrimPrefix(string(src), "\ufeff")
	var out strings.Builder
	out.Grow(len(s) + 32)
	n := len(s)
	for i := 0; i < n; {
		c := s[i]
		// 注释
		if c == '/' && i+1 < n && s[i+1] == '/' {
			for i < n && s[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && s[i+1] == '*' {
			i += 2
			for i+1 < n && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			}
			continue
		}
		// 字符串：单引号转双引号
		if c == '"' || c == '\'' {
			quote := c
			out.WriteByte('"')
			i++
			for i < n {
				ch := s[i]
				if ch == '\\' && i+1 < n {
					next := s[i+1]
					if next == '\'' && quote == '\'' {
						out.WriteByte('\'')
					} else if next == '\n' {
						// 行继续：忽略换行
					} else if next == '\r' {
						// 忽略
					} else {
						out.WriteByte('\\')
						out.WriteByte(next)
					}
					i += 2
					continue
				}
				if ch == quote {
					out.WriteByte('"')
					i++
					break
				}
				if ch == '"' && quote == '\'' {
					out.WriteString(`\"`)
					i++
					continue
				}
				if ch == '\n' {
					out.WriteString(`\n`)
					i++
					continue
				}
				if ch == '\r' {
					i++
					continue
				}
				if ch < 0x20 {
					fmt.Fprintf(&out, `\u%04x`, ch)
					i++
					continue
				}
				out.WriteByte(ch)
				i++
			}
			continue
		}
		// 无引号键：标识符后紧跟冒号时加引号
		if c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80 {
			start := i
			for i < n {
				ch := s[i]
				if ch == '_' || ch == '$' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch >= 0x80 {
					i++
					continue
				}
				break
			}
			word := s[start:i]
			j := i
			for j < n && (s[j] == ' ' || s[j] == '\t' || s[j] == '\r' || s[j] == '\n') {
				j++
			}
			if j < n && s[j] == ':' {
				// 保留 true/false/null 作为值；它们后面不会紧跟冒号。
				b, _ := json.Marshal(word)
				out.Write(b)
			} else {
				out.WriteString(word)
			}
			continue
		}
		out.WriteByte(c)
		i++
	}
	// 去掉尾逗号（字符串外的 , 后跟 } 或 ]）
	raw := out.String()
	var clean strings.Builder
	clean.Grow(len(raw))
	inStr := false
	esc := false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if inStr {
			clean.WriteByte(ch)
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		if ch == '"' {
			inStr = true
			clean.WriteByte(ch)
			continue
		}
		if ch == ',' {
			j := i + 1
			for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t' || raw[j] == '\r' || raw[j] == '\n') {
				j++
			}
			if j < len(raw) && (raw[j] == '}' || raw[j] == ']') {
				continue // 丢弃尾逗号
			}
		}
		clean.WriteByte(ch)
	}
	return []byte(clean.String()), nil
}

func openclawPathCandidates(home string, getenv func(string) string) []string {
	var cands []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		for _, ex := range cands {
			if ex == p {
				return
			}
		}
		cands = append(cands, p)
	}
	if v := strings.TrimSpace(getenv("OPENCLAW_CONFIG")); v != "" {
		if strings.HasSuffix(strings.ToLower(v), ".json") || strings.HasSuffix(strings.ToLower(v), ".json5") {
			add(v)
		} else {
			add(filepath.Join(v, "openclaw.json"))
		}
	}
	if v := strings.TrimSpace(getenv("OPENCLAW_HOME")); v != "" {
		add(filepath.Join(v, "openclaw.json"))
	}
	if home != "" {
		add(filepath.Join(home, ".openclaw", "openclaw.json"))
	}
	if ap := strings.TrimSpace(getenv("APPDATA")); ap != "" {
		add(filepath.Join(ap, "openclaw", "openclaw.json"))
	}
	if up := strings.TrimSpace(getenv("USERPROFILE")); up != "" {
		add(filepath.Join(up, ".openclaw", "openclaw.json"))
	}
	if xdg := strings.TrimSpace(getenv("XDG_CONFIG_HOME")); xdg != "" {
		add(filepath.Join(xdg, "openclaw", "openclaw.json"))
	}
	return cands
}

func resolveOpenClawConfig(explicit, home string, getenv func(string) string) (path string, exists bool) {
	cands := openclawPathCandidates(home, getenv)
	if explicit != "" {
		cands = append([]string{explicit}, cands...)
	}
	for _, p := range cands {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	if len(cands) > 0 {
		return cands[0], false
	}
	return filepath.Join(home, ".openclaw", "openclaw.json"), false
}

func openclawDefaultConfigPath(home string) string {
	return filepath.Join(home, ".openclaw", "openclaw.json")
}

// openclawCandidateBinaries 枚举 PATH 中所有可能的 OpenClaw 入口（按优先级去重）。
// Windows 上常见多份安装并存（如便携 exe 与 npm 全局 shim），需要全部检查后再选支持 MCP 的版本。
func openclawCandidateBinaries(lookPath func(string) (string, error)) []string {
	names := []string{"openclaw"}
	if runtime.GOOS == "windows" {
		names = []string{"openclaw", "openclaw.exe", "openclaw.cmd", "openclaw.bat"}
	}
	var out []string
	seen := map[string]bool{}
	for _, n := range names {
		if p, err := lookPath(n); err == nil && strings.TrimSpace(p) != "" {
			key := strings.ToLower(filepath.Clean(p))
			if !seen[key] {
				seen[key] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// openclawBannerVersion 从 CLI 帮助/横幅输出中解析形如 "OpenClaw 2026.7.1-2 (0790d9f)" 的版本串。
func openclawBannerVersion(out string) string {
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		idx := strings.Index(line, "OpenClaw ")
		if idx < 0 {
			continue
		}
		v := line[idx:]
		if i := strings.Index(v, " —"); i > 0 {
			v = v[:i]
		}
		v = strings.TrimSpace(v)
		if !strings.Contains(v, "OpenClaw 20") {
			continue
		}
		if len(v) > 80 {
			v = v[:80]
		}
		return v
	}
	return ""
}

// openclawProbe 用一次 `mcp --help` 同时完成版本获取与 MCP 子命令能力探测：
// 旧版只有全局帮助（无 mcp.servers / channel bridge 字样），新版输出 `Usage: openclaw mcp ...`。
// 新版 Node CLI 冷启动可能耗时 10s 以上，因此单次探测超时放宽到 20s。
func openclawProbe(ctx context.Context, binary string) (version string, supportsMCP bool) {
	if binary == "" {
		return "", false
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := runExternalCommand(cctx, binary, "mcp", "--help")
	if err != nil && out == "" {
		return "", false
	}
	low := strings.ToLower(out)
	supportsMCP = strings.Contains(low, "usage: openclaw mcp") || strings.Contains(low, "manage openclaw mcp.servers") || strings.Contains(low, "channel bridge")
	version = openclawBannerVersion(out)
	if version == "" {
		version = openclawVersion(ctx, binary)
	}
	return version, supportsMCP
}

// runExternalCommand 执行本机命令；Windows 下 .cmd/.bat 通过 cmd.exe 包装，避免 CreateProcess 无法直接执行批处理。
func runExternalCommand(ctx context.Context, path string, args ...string) (string, error) {
	var cmd *exec.Cmd
	low := strings.ToLower(path)
	if runtime.GOOS == "windows" && (strings.HasSuffix(low, ".cmd") || strings.HasSuffix(low, ".bat")) {
		// 通过 cmd 内建 call 执行批处理，避免直接拼接带引号命令行时被 cmd /s 误剥离引号
		cargs := append([]string{"/d", "/s", "/c", "call", path}, args...)
		cmd = exec.CommandContext(ctx, "cmd.exe", cargs...)
	} else {
		cmd = exec.CommandContext(ctx, path, args...)
	}
	var buf limitedBuffer
	buf.max = 16 << 10
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := strings.TrimSpace(buf.String())
	if err != nil {
		if out != "" {
			return out, fmt.Errorf("%v: %s", err, orgSnippet(out, 300))
		}
		return out, err
	}
	return out, nil
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len() < l.max {
		remain := l.max - l.buf.Len()
		if len(p) > remain {
			l.buf.Write(p[:remain])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string { return l.buf.String() }

func openclawVersion(ctx context.Context, binary string) string {
	if binary == "" {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := runExternalCommand(cctx, binary, "--version")
	if err != nil && out == "" {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 0 {
		return ""
	}
	v := strings.TrimSpace(lines[0])
	if len(v) > 80 {
		v = v[:80]
	}
	return v
}

func openclawToolVersion(ctx context.Context, lookPath func(string) (string, error), names ...string) (string, string, bool) {
	for _, n := range names {
		if p, err := lookPath(n); err == nil && strings.TrimSpace(p) != "" {
			cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			out, _ := runExternalCommand(cctx, p, "--version")
			cancel()
			return p, strings.TrimSpace(out), true
		}
	}
	return "", "", false
}

type openclawGatewayConn struct {
	Port        int
	Bind        string
	Mode        string
	AuthMode    string
	Token       string
	Password    string
	UsesSecret  bool
	ChatEnabled bool
}

func openclawExtractGateway(cfg map[string]interface{}) openclawGatewayConn {
	gc := openclawGatewayConn{Port: DefaultOpenClawPort, Bind: "loopback", Mode: "local"}
	gw := asMap(cfg["gateway"])
	if gw == nil {
		return gc
	}
	if p, ok := asNumber(gw["port"]); ok && p >= 1 && p <= 65535 {
		gc.Port = int(p)
	}
	if v := asString(gw["bind"]); v != "" {
		gc.Bind = v
	}
	if v := asString(gw["mode"]); v != "" {
		gc.Mode = v
	}
	if auth := asMap(gw["auth"]); auth != nil {
		gc.AuthMode = asString(auth["mode"])
		if s, ok := auth["token"].(string); ok {
			gc.Token = strings.TrimSpace(s)
		} else if _, ok := auth["token"]; ok {
			gc.UsesSecret = true
		}
		if s, ok := auth["password"].(string); ok {
			gc.Password = strings.TrimSpace(s)
		} else if _, ok := auth["password"]; ok {
			gc.UsesSecret = true
		}
		if gc.AuthMode == "" {
			if gc.Token != "" {
				gc.AuthMode = "token"
			} else if gc.Password != "" {
				gc.AuthMode = "password"
			}
		}
	}
	if httpCfg := asMap(gw["http"]); httpCfg != nil {
		if eps := asMap(httpCfg["endpoints"]); eps != nil {
			if cc := asMap(eps["chatCompletions"]); cc != nil {
				gc.ChatEnabled = cc["enabled"] == true
			}
		}
	}
	return gc
}

func openclawExtractModelPrimary(cfg map[string]interface{}) string {
	if agents := asMap(cfg["agents"]); agents != nil {
		if def := asMap(agents["defaults"]); def != nil {
			if m := def["model"]; m != nil {
				if s := asString(m); s != "" {
					return s
				}
				if mm := asMap(m); mm != nil {
					if s := asString(mm["primary"]); s != "" {
						return s
					}
				}
			}
		}
	}
	if s := asString(cfg["model"]); s != "" {
		return s
	}
	return ""
}

func openclawExtractAgents(cfg map[string]interface{}) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	agents := asMap(cfg["agents"])
	if agents == nil {
		return out
	}
	for _, key := range []string{"list", "agents", "entries"} {
		if arr := asSlice(agents[key]); arr != nil {
			for _, it := range arr {
				if m := asMap(it); m != nil {
					add(asString(m["id"]))
					add(asString(m["name"]))
				} else if s := asString(it); s != "" {
					add(s)
				}
			}
		} else if m := asMap(agents[key]); m != nil {
			for _, k := range openclawSortedKeys(m) {
				add(k)
			}
		}
	}
	if len(out) == 0 {
		for _, k := range openclawSortedKeys(agents) {
			if k == "defaults" || k == "list" || k == "agents" || k == "entries" {
				continue
			}
			if m := asMap(agents[k]); m != nil {
				add(k)
			}
		}
	}
	return out
}

func openclawExtractNames(v interface{}) []string {
	var out []string
	if m := asMap(v); m != nil {
		for _, k := range openclawSortedKeys(m) {
			// 只返回已启用或未显式关闭的名字
			if em := asMap(m[k]); em != nil {
				if en, ok := em["enabled"].(bool); ok && !en {
					continue
				}
			} else if b, ok := m[k].(bool); ok && !b {
				continue
			}
			out = append(out, k)
		}
		return out
	}
	if arr := asSlice(v); arr != nil {
		for _, it := range arr {
			if s := asString(it); s != "" {
				out = append(out, s)
			} else if m := asMap(it); m != nil {
				s := asString(m["id"])
				if s == "" {
					s = asString(m["name"])
				}
				if s != "" {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func openclawCountItems(v interface{}) int {
	if m := asMap(v); m != nil {
		return len(m)
	}
	if a := asSlice(v); a != nil {
		return len(a)
	}
	return 0
}

func discoverOpenClaw(ctx context.Context, env openclawEnv) OpenClawAnalysis {
	lookPath := env.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	getenv := os.Getenv
	home := env.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	an := OpenClawAnalysis{GatewayURL: fmt.Sprintf("http://127.0.0.1:%d", DefaultOpenClawPort), Port: DefaultOpenClawPort, AnalyzedAt: Now(), Bind: "loopback", Mode: "local"}

	// 1) 可执行文件与版本：枚举全部候选，优先选择支持 `openclaw mcp serve` 的入口
	cands := openclawCandidateBinaries(lookPath)
	if len(cands) > 0 {
		an.Installed = true
		pick := cands[0]
		pickVersion := ""
		pickMCP := false
		if env.SkipCmd {
			an.BinaryPath = pick
		} else {
			type candInfo struct {
				path, version string
				mcp           bool
			}
			infos := make([]candInfo, 0, len(cands))
			for _, c := range cands {
				ci := candInfo{path: c}
				ci.version, ci.mcp = openclawProbe(ctx, c)
				infos = append(infos, ci)
			}
			chosen := infos[0]
			for _, ci := range infos {
				if ci.mcp {
					chosen = ci
					break
				}
			}
			pick, pickVersion, pickMCP = chosen.path, chosen.version, chosen.mcp
			an.BinaryPath = pick
			an.Version = pickVersion
			an.MCPBridgeSupported = pickMCP
			if !pickMCP {
				an.Warnings = append(an.Warnings, "当前 OpenClaw 入口不支持 `openclaw mcp serve`（可能版本较旧或不是 npm 全局安装入口）："+pick+"；请升级 npm 版 OpenClaw 后再启用对话桥")
			}
			if len(cands) > 1 && !strings.EqualFold(filepath.Clean(pick), filepath.Clean(cands[0])) {
				an.Warnings = append(an.Warnings, "检测到多个 OpenClaw 入口，已自动选择支持 MCP 的版本："+pick+"（"+pickVersion+"）")
			}
		}
	}
	if !env.SkipCmd {
		if _, nv, ok := openclawToolVersion(ctx, lookPath, "node", "node.exe"); ok {
			an.NodeVersion = nv
		}
		npmNames := []string{"npm"}
		if runtime.GOOS == "windows" {
			npmNames = []string{"npm.cmd", "npm"}
		}
		if _, npmv, ok := openclawToolVersion(ctx, lookPath, npmNames...); ok {
			an.NpmAvailable = true
			an.NpmVersion = npmv
		}
	}
	if an.NpmAvailable {
		an.InstallHint = "可通过 npm 一键安装/更新：npm install -g openclaw@latest"
	} else {
		an.InstallHint = "未检测到 npm：请先安装 Node.js 22+（含 npm），再回来一键安装 OpenClaw"
	}

	// 2) 配置文件
	cfgPath, cfgExists := resolveOpenClawConfig(env.ConfigPath, home, getenv)
	if env.ConfigPath != "" {
		cfgPath = env.ConfigPath
		_, statErr := os.Stat(cfgPath)
		cfgExists = statErr == nil
	}
	an.ConfigPath = cfgPath
	an.ConfigFound = cfgExists
	var cfg map[string]interface{}
	if !cfgExists {
		an.Warnings = append(an.Warnings, "尚未发现 OpenClaw 配置文件（预期位于 ~/.openclaw/openclaw.json）；如未安装/未初始化，请先安装并运行 openclaw onboard")
	} else {
		raw, rerr := os.ReadFile(cfgPath)
		if rerr != nil {
			an.ConfigError = "读取配置失败: " + orgSnippet(rerr.Error(), 200)
			an.Warnings = append(an.Warnings, an.ConfigError)
		} else if len(raw) > 4<<20 {
			an.ConfigError = "配置文件超过 4 MiB，已拒绝解析"
			an.Warnings = append(an.Warnings, an.ConfigError)
		} else {
			js, jerr := json5ToJSON(raw)
			if jerr != nil {
				an.ConfigError = "JSON5 规范化失败: " + orgSnippet(jerr.Error(), 200)
				an.Warnings = append(an.Warnings, an.ConfigError)
			} else if uerr := json.Unmarshal(js, &cfg); uerr != nil {
				an.ConfigError = "配置解析失败（已尝试兼容 JSON5）: " + orgSnippet(uerr.Error(), 200)
				an.Warnings = append(an.Warnings, an.ConfigError)
			} else if cfg == nil {
				an.ConfigError = "配置文件顶层不是对象"
				an.Warnings = append(an.Warnings, an.ConfigError)
			} else {
				an.ConfigValid = true
				an.ConfigError = ""
			}
		}
	}

	// 3) 结构化分析
	if an.ConfigValid && cfg != nil {
		gc := openclawExtractGateway(cfg)
		an.Port = gc.Port
		an.Bind = gc.Bind
		an.Mode = gc.Mode
		an.AuthMode = gc.AuthMode
		an.AuthUsesSecretRef = gc.UsesSecret
		an.AuthConfigured = gc.AuthMode == "trusted-proxy" || gc.AuthMode == "token" && (gc.Token != "" || gc.UsesSecret) || gc.AuthMode == "password" && (gc.Password != "" || gc.UsesSecret) || gc.AuthMode == "none"
		an.ChatCompletionsOn = gc.ChatEnabled
		an.GatewayURL = fmt.Sprintf("http://127.0.0.1:%d", gc.Port)
		if an.AuthMode == "" && (gc.Token != "" || gc.Password != "" || gc.UsesSecret) {
			an.AuthConfigured = true
		}
		if gc.Bind != "" && gc.Bind != "loopback" && gc.Bind != "auto" && gc.Bind != "tailnet" && (gc.AuthMode == "" || gc.AuthMode == "none") {
			an.Warnings = append(an.Warnings, "gateway.bind="+gc.Bind+" 可能暴露到非回环网络，但未检测到鉴权配置（gateway.auth.mode）")
		}
		an.ModelPrimary = orgSnippet(openclawExtractModelPrimary(cfg), 120)
		if models := asMap(cfg["models"]); models != nil {
			an.ProviderNames = openclawExtractNames(models["providers"])
		}
		if len(an.ProviderNames) == 0 {
			an.ProviderNames = openclawExtractNames(cfg["providers"])
		}
		an.ChannelNames = openclawExtractNames(cfg["channels"])
		an.AgentIDs = openclawExtractAgents(cfg)
		an.SkillCount = openclawCountItems(cfg["skills"])
		an.PluginCount = openclawCountItems(cfg["plugins"])
		if mcpCfg := asMap(cfg["mcp"]); mcpCfg != nil {
			if servers := asMap(mcpCfg["servers"]); servers != nil {
				for _, name := range openclawSortedKeys(servers) {
					sm := asMap(servers[name])
					if sm == nil {
						an.MCPServers = append(an.MCPServers, OpenClawMCPServerInfo{Name: name, Enabled: true})
						continue
					}
					info := OpenClawMCPServerInfo{Name: name, Enabled: true}
					if en, ok := sm["enabled"].(bool); ok {
						info.Enabled = en
					}
					info.URL = orgSnippet(asString(sm["url"]), 240)
					info.Command = orgSnippet(asString(sm["command"]), 160)
					info.Transport = strings.ToLower(asString(sm["transport"]))
					if info.Transport == "" {
						if info.URL != "" {
							info.Transport = "http"
						} else if info.Command != "" {
							info.Transport = "stdio"
						}
					}
					if info.URL != "" && info.Command != "" {
						an.Warnings = append(an.Warnings, "mcp.servers."+name+" 同时包含 url 与 command，OpenClaw 可能拒绝或警告")
					}
					an.MCPServers = append(an.MCPServers, info)
					if name == "tarsmind" {
						cp := info
						an.TarsMindEntry = &cp
						an.TarsMindLinked = info.Enabled && (info.URL != "" || info.Command != "")
					}
				}
			}
		}

		// 4) 网关探活（只读 GET /，只带内存中的令牌，不落日志）
		if !env.SkipProbe {
			client := env.HTTPClient
			if client == nil {
				client = &http.Client{Timeout: 1500 * time.Millisecond}
			}
			probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			req, rerr := http.NewRequestWithContext(probeCtx, http.MethodGet, strings.TrimRight(an.GatewayURL, "/")+"/", nil)
			if rerr == nil {
				if gc.Token != "" {
					req.Header.Set("Authorization", "Bearer "+gc.Token)
				} else if gc.Password != "" {
					req.SetBasicAuth("", gc.Password)
				}
				resp, perr := client.Do(req)
				if perr != nil {
					an.GatewayProbe = "未连接：" + orgSnippet(perr.Error(), 160)
				} else {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
					_ = resp.Body.Close()
					an.GatewayProbe = fmt.Sprintf("HTTP %d", resp.StatusCode)
					if resp.StatusCode >= 200 && resp.StatusCode < 500 {
						an.GatewayReachable = true
					}
					if resp.StatusCode == 401 || resp.StatusCode == 403 {
						an.Warnings = append(an.Warnings, "OpenClaw 网关有响应但鉴权未通过（"+an.GatewayProbe+"）；请检查 gateway.auth 配置")
					}
				}
			}
			cancel()
			if !an.GatewayReachable && an.GatewayProbe == "" {
				an.GatewayProbe = "未连接"
			}
			if !an.GatewayReachable {
				an.Warnings = append(an.Warnings, "本机 OpenClaw 网关未连通（"+an.GatewayURL+"）：可能未启动（openclaw gateway）或端口不同")
			}
		}
	}

	if an.Installed && !an.ConfigFound {
		an.Warnings = append(an.Warnings, "已发现 openclaw 可执行文件，但尚未找到 openclaw.json；可运行 openclaw onboard 初始化")
	}
	if !an.Installed && !an.ConfigFound {
		an.Warnings = append(an.Warnings, "本机未检测到 OpenClaw 程序与配置：可在本页通过 npm 安装，或按官方文档安装后回来一键发现")
	}
	return an
}

// ---------- 配置写回（备份 + 原子写） ----------

func openclawLoadConfigForEdit(path string) (map[string]interface{}, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]interface{}{}, false, nil
		}
		return nil, false, err
	}
	if len(raw) > 4<<20 {
		return nil, true, errors.New("配置文件超过 4 MiB，拒绝改写")
	}
	if strings.TrimSpace(string(raw)) == "" {
		return map[string]interface{}{}, true, nil
	}
	js, jerr := json5ToJSON(raw)
	if jerr != nil {
		return nil, true, fmt.Errorf("解析现有配置失败（为避免破坏原文件已中止）: %v", jerr)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal(js, &cfg); err != nil || cfg == nil {
		if err == nil {
			err = errors.New("顶层不是 JSON 对象")
		}
		return nil, true, fmt.Errorf("解析现有配置失败（为避免破坏原文件已中止）: %v", err)
	}
	return cfg, true, nil
}

func openclawBackupFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	bak := path + ".bak-" + time.Now().Format("20060102-150405")
	if err := os.WriteFile(bak, raw, 0o600); err != nil {
		return "", err
	}
	return bak, nil
}

func openclawWriteConfig(path string, cfg map[string]interface{}) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows 某些文件系统不允许覆盖式改名：退回直接写入。
		if werr := os.WriteFile(path, b, 0o600); werr != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("写入配置失败: %v / %v", err, werr)
		}
		_ = os.Remove(tmp)
	}
	return nil
}

func openclawEnsureMap(parent map[string]interface{}, key string) (map[string]interface{}, error) {
	if v, ok := parent[key]; ok && v != nil {
		m, ok := v.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("配置字段 %s 不是对象，拒绝覆盖", key)
		}
		return m, nil
	}
	m := map[string]interface{}{}
	parent[key] = m
	return m, nil
}

// openclawLinkTarsMind 把 TarsMind MCP 写入 OpenClaw 配置的 mcp.servers.tarsmind；返回备份路径与脱敏条目。
func openclawLinkTarsMind(configPath, mcpURL, token string) (backup string, entry OpenClawMCPServerInfo, err error) {
	cfg, existed, lerr := openclawLoadConfigForEdit(configPath)
	if lerr != nil {
		return "", entry, lerr
	}
	mcpCfg, e1 := openclawEnsureMap(cfg, "mcp")
	if e1 != nil {
		return "", entry, e1
	}
	servers, e2 := openclawEnsureMap(mcpCfg, "servers")
	if e2 != nil {
		return "", entry, e2
	}
	prev := map[string]interface{}{}
	if p, ok := servers["tarsmind"].(map[string]interface{}); ok {
		prev = p
	}
	headers := map[string]interface{}{}
	if h, ok := prev["headers"].(map[string]interface{}); ok {
		for k, v := range h {
			headers[k] = v
		}
	}
	headers["Authorization"] = "Bearer " + token
	next := map[string]interface{}{
		"url":       strings.TrimRight(mcpURL, "/"),
		"transport": "streamable-http",
		"enabled":   true,
		"headers":   headers,
	}
	// 保留用户在这个条目上额外设置的非冲突字段（例如toolFilter、timeout）。
	for k, v := range prev {
		if _, taken := next[k]; taken {
			continue
		}
		if k == "command" || k == "args" || k == "env" || k == "cwd" {
			continue // 旧 stdio 字段不能与 url 混用
		}
		next[k] = v
	}
	servers["tarsmind"] = next
	if existed {
		if backup, err = openclawBackupFile(configPath); err != nil {
			return "", entry, fmt.Errorf("备份 OpenClaw 配置失败: %w", err)
		}
	}
	if err = openclawWriteConfig(configPath, cfg); err != nil {
		return backup, entry, err
	}
	entry = OpenClawMCPServerInfo{Name: "tarsmind", Transport: "streamable-http", Enabled: true, URL: strings.TrimRight(mcpURL, "/")}
	return backup, entry, nil
}

// openclawUnlinkTarsMind 从 OpenClaw 配置移除 mcp.servers.tarsmind（同样先备份）。
func openclawUnlinkTarsMind(configPath string) (backup string, removed bool, err error) {
	cfg, existed, lerr := openclawLoadConfigForEdit(configPath)
	if lerr != nil {
		return "", false, lerr
	}
	if !existed {
		return "", false, nil
	}
	mcpCfg := asMap(cfg["mcp"])
	if mcpCfg == nil {
		return "", false, nil
	}
	servers := asMap(mcpCfg["servers"])
	if servers == nil {
		return "", false, nil
	}
	if _, ok := servers["tarsmind"]; !ok {
		return "", false, nil
	}
	delete(servers, "tarsmind")
	if backup, err = openclawBackupFile(configPath); err != nil {
		return "", false, err
	}
	if err = openclawWriteConfig(configPath, cfg); err != nil {
		return backup, false, err
	}
	return backup, true, nil
}

// openclawBridgeServer 为 TarsMind 生成连接 OpenClaw 的 stdio MCP 桥配置（openclaw mcp serve）。
// 令牌写入本机 0600 文件，MCP 服务器参数里只出现文件路径，不把密钥明文塞进 platform.json。
func (s *Server) openclawBridgeServer(binary, configPath string) (MCPServer, bool) {
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return MCPServer{}, false
	}
	js, err := json5ToJSON(raw)
	if err != nil {
		return MCPServer{}, false
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal(js, &cfg); err != nil {
		return MCPServer{}, false
	}
	gc := openclawExtractGateway(cfg)
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d", gc.Port)
	args := []string{"mcp", "serve", "--url", wsURL}
	dataDir := s.DataDir
	if strings.TrimSpace(dataDir) == "" {
		home, _ := os.UserHomeDir()
		dataDir = filepath.Join(home, ".tarsmind")
	}
	_ = os.MkdirAll(dataDir, 0o700)
	switch {
	case gc.Token != "":
		tp := filepath.Join(dataDir, "openclaw-gateway.token")
		if err := os.WriteFile(tp, []byte(gc.Token+"\n"), 0o600); err != nil {
			return MCPServer{}, false
		}
		args = append(args, "--token-file", tp)
	case gc.Password != "":
		pp := filepath.Join(dataDir, "openclaw-gateway.password")
		if err := os.WriteFile(pp, []byte(gc.Password+"\n"), 0o600); err != nil {
			return MCPServer{}, false
		}
		args = append(args, "--password-file", pp)
	case gc.AuthMode == "none" || gc.AuthMode == "":
		// 无需鉴权的本地网关：直接连接。
	default:
		// 令牌使用 SecretRef/trusted-proxy 等无法提取的形态：不生成半残配置。
		return MCPServer{}, false
	}
	return MCPServer{Name: "OpenClaw 对话桥", Transport: "stdio", Command: binary, Args: args}, true
}

// openclawEnvDefaults 构造生产环境用的发现配置。
func openclawEnvDefaults() openclawEnv {
	return openclawEnv{}
}
