// tarsmind 是 TarsMind 的单二进制入口：本地服务 + .tmind 校验/信息/导出工具。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/HP-jh/TarsMind/internal/tmind"
)

func usage() {
	fmt.Print(`TarsMind ` + tmind.Version + ` — ` + tmind.Positioning + `

用法:
  tarsmind serve   [--addr 127.0.0.1:18892] [--data DIR] [--gateway URL] [--mesh-port N] [--no-browser] [--print-token-hint]
  tarsmind validate <file.tmind>
  tarsmind info      <file.tmind>
  tarsmind export   <file.tmind> --out DIR [--mindmap-only]
  tarsmind import   <old.mindmap.json> --out FILE.tmind [--doc TEXT]
  tarsmind tools    [--server URL] [--data DIR] [--token TOKEN]
  tarsmind tool     <name> [--project ID] [--node ID] [--arg k=v ...] [--json JSON]
  tarsmind nodes    --project ID
  tarsmind node-run --project ID --node ID
  tarsmind agent-chat <agentId> <prompt...> [--session ID]
  tarsmind map-test  --project ID
  tarsmind snapshots --project ID
  tarsmind rollback  --project ID --snapshot ID [--no-doc]
  tarsmind optimize  --project ID [--agent ID] [--instruction TEXT] [--no-auto-rollback]
  tarsmind org       --project ID
  tarsmind org-plan  --project ID --goal TEXT [--mode co_ceo|human_ceo|ai_ceo|advisor] [--ceo ID] [--agents a,b] [--charter TEXT] [--instruction TEXT] [--auto-approve] [--auto-replan]
  tarsmind org-mode  --project ID --mode co_ceo|human_ceo|ai_ceo|advisor
  tarsmind org-approve --project ID
  tarsmind org-cycle --project ID [--parallel N] [--instruction TEXT] [--auto-continue] [--max-cycles N]
  tarsmind org-replan --project ID [--instruction TEXT]
  tarsmind org-directive --project ID --text TEXT
  tarsmind org-decide --project ID (--decision ID | --task ID) --choice TEXT [--note TEXT]
  tarsmind org-task-update --project ID --task ID --json '{"priority":1,"assigneeAgentId":"agt-..."}'
  tarsmind org-pause / org-resume --project ID
  tarsmind kb        --project ID
  tarsmind kb-search --project ID --query TEXT [--top-k N]
  tarsmind kb-add    --project ID --kind note|file|folder [--name TEXT] [--path PATH] [--content TEXT]
  tarsmind kb-reindex --project ID
  tarsmind version
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	switch cmd {
	case "version", "--version", "-v":
		fmt.Printf("%s %s (format %s v%d)\n", tmind.AppName, tmind.Version, tmind.FormatName, tmind.FormatVersion)
	case "validate":
		os.Exit(cmdValidate(args))
	case "info":
		os.Exit(cmdInfo(args))
	case "export":
		os.Exit(cmdExport(args))
	case "import":
		os.Exit(cmdImport(args))
	case "serve":
		os.Exit(cmdServe(args))
	case "tools":
		os.Exit(cmdTools(args))
	case "tool":
		os.Exit(cmdTool(args))
	case "nodes":
		os.Exit(cmdNodes(args))
	case "node-run":
		os.Exit(cmdNodeRun(args))
	case "agent-chat":
		os.Exit(cmdAgentChat(args))
	case "map-test":
		os.Exit(cmdMapTest(args))
	case "snapshots":
		os.Exit(cmdSnapshots(args))
	case "rollback":
		os.Exit(cmdRollback(args))
	case "optimize":
		os.Exit(cmdOptimize(args))
	case "org":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_get", "org"))
	case "org-mode":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_mode", "org-mode"))
	case "kb":
		os.Exit(cmdOrgSimple(args, "tarsmind_kb_get", "kb"))
	case "kb-search":
		os.Exit(cmdOrgSimple(args, "tarsmind_kb_search", "kb-search"))
	case "kb-add":
		os.Exit(cmdOrgSimple(args, "tarsmind_kb_add", "kb-add"))
	case "kb-reindex":
		os.Exit(cmdOrgSimple(args, "tarsmind_kb_reindex", "kb-reindex"))
	case "org-approve":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_approve", "org-approve"))
	case "org-cycle":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_cycle", "org-cycle"))
	case "org-replan":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_replan", "org-replan"))
	case "org-pause":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_pause", "org-pause"))
	case "org-resume":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_resume", "org-resume"))
	case "org-plan":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_plan", "org-plan"))
	case "org-directive":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_directive", "org-directive"))
	case "org-decide":
		os.Exit(cmdOrgSimple(args, "tarsmind_org_decide", "org-decide"))
	case "org-task-update":
		os.Exit(cmdOrgTaskUpdate(args))
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintln(os.Stderr, "未知命令:", cmd)
		usage()
		os.Exit(2)
	}
}

func cmdValidate(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "用法: tarsmind validate <file.tmind>")
		return 2
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取失败:", err)
		return 1
	}
	c, err := tmind.Unpack(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "INVALID:", err)
		return 1
	}
	info := tmind.GetInfo(c)
	fmt.Printf("VALID: %s — %d 节点 / %d 层 / %d 事件 / %d 运行记录\n", info.Name, info.Nodes, info.Layers, info.Events, info.Runs)
	return 0
}

func cmdInfo(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "用法: tarsmind info <file.tmind>")
		return 2
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取失败:", err)
		return 1
	}
	c, err := tmind.Unpack(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取失败:", err)
		return 1
	}
	i := tmind.GetInfo(c)
	fmt.Printf("app: %s %s\nformat: %s v%d\nid: %s\nname: %s\npositioning: %s\nnodes: %d\nlayers: %d\nevents: %d\nruns: %d\ndocBytes: %d\nattachments: %d\nhasDocx: %v\nfiles: %s\n",
		tmind.AppName, i.AppVersion, i.Format, i.FormatVer, i.ID, i.Name, i.Positioning, i.Nodes, i.Layers, i.Events, i.Runs, i.DocBytes, i.Attachments, i.HasDocx, strings.Join(i.Files, ", "))
	return 0
}

func cmdExport(args []string) int {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	out := fs.String("out", "", "输出目录")
	mmOnly := fs.Bool("mindmap-only", false, "只导出 mindmap.json")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"out": true})); err != nil || fs.NArg() != 1 || *out == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind export <file.tmind> --out DIR [--mindmap-only]")
		return 2
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取失败:", err)
		return 1
	}
	c, err := tmind.Unpack(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取失败:", err)
		return 1
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建输出目录失败:", err)
		return 1
	}
	if *mmOnly {
		saved, err := os.Create(filepath.Join(*out, "mindmap.json"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		_, _ = saved.WriteString(mustJSON(c.Mindmap))
		saved.Close()
		fmt.Println("已导出:", filepath.Join(*out, "mindmap.json"))
		return 0
	}
	_ = os.WriteFile(filepath.Join(*out, "document.md"), []byte(c.Doc), 0o644)
	_ = os.WriteFile(filepath.Join(*out, "mindmap.json"), []byte(mustJSON(c.Mindmap)), 0o644)
	_ = os.WriteFile(filepath.Join(*out, "timeline.json"), []byte(mustJSON(c.Timeline)), 0o644)
	_ = os.WriteFile(filepath.Join(*out, "manifest.json"), []byte(mustJSON(c.Manifest)), 0o644)
	if len(c.Docx) > 0 {
		_ = os.WriteFile(filepath.Join(*out, "word.docx"), c.Docx, 0o644)
	}
	if len(c.Attachments) > 0 {
		ad := filepath.Join(*out, "attachments")
		_ = os.MkdirAll(ad, 0o755)
		for name, b := range c.Attachments {
			_ = os.WriteFile(filepath.Join(ad, filepath.Base(name)), b, 0o644)
		}
	}
	fmt.Println("已导出到:", *out)
	return 0
}

func cmdImport(args []string) int {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	out := fs.String("out", "", "输出 .tmind 路径")
	doc := fs.String("doc", "", "附加文档正文（Markdown）")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"out": true, "doc": true})); err != nil || fs.NArg() != 1 || *out == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind import <old.mindmap.json> --out FILE.tmind [--doc TEXT]")
		return 2
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取失败:", err)
		return 1
	}
	mm, err := tmind.ImportMindmapJSON(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "导入失败:", err)
		return 1
	}
	c := &tmind.Container{Doc: *doc, DocVersion: 1, Mindmap: mm, Timeline: tmind.Timeline{Version: 1}, Attachments: map[string][]byte{}}
	for i := range c.Mindmap.Nodes {
		if c.Mindmap.Nodes[i].Status == "" {
			c.Mindmap.Nodes[i].Status = "pending"
		}
	}
	packed, err := tmind.Pack(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打包失败:", err)
		return 1
	}
	if err := os.WriteFile(*out, packed, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "写入失败:", err)
		return 1
	}
	fmt.Printf("已生成 %s（%d 节点，%d 字节）\n", *out, len(mm.Nodes), len(packed))
	return 0
}

func mustJSON(v interface{}) string {
	b, err := jsonMarshalIndent(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func cmdServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:18892", "监听地址（默认 18892，避开 TSG 网关的 18889/18890）")
	data := fs.String("data", "", "数据目录（默认用户目录下 .tarsmind）")
	gw := fs.String("gateway", "", "TarsSecureGuard 网关地址（默认 http://127.0.0.1:18889，仅用于只读探测/密钥交互）")
	meshPort := fs.Int("mesh-port", 0, "mesh 局域网发现 UDP 端口（0=沿用配置默认 18891；-1=关闭自动发现）")
	noBrowser := fs.Bool("no-browser", false, "不自动打开浏览器")
	token := fs.String("token", "", "访问令牌（默认读取/生成 data/access-key.txt）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *data == "" {
		home, _ := os.UserHomeDir()
		*data = filepath.Join(home, ".tarsmind")
	}
	srv, err := tmind.NewServer(*data, *token, *gw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		return 1
	}
	if *meshPort != 0 {
		_ = srv.Mesh.SetDiscoveryPort(*meshPort)
	}
	if *addr != "" {
		srv.LocalURL = "http://" + *addr
	}
	if *addr != "" {
		srv.Mesh.SetIdentity("", "", "http://"+*addr, "", "", -1)
	}
	url := "http://" + *addr + "/"
	ctx, cancel := context.WithCancel(context.Background())
	go srv.Mesh.Start(ctx)
	meshRunning, meshAddr := srv.Mesh.WaitDiscovery(800 * time.Millisecond)
	fmt.Printf("%s %s 已启动：%s\n数据目录：%s\n访问令牌：%s（完整令牌见 %s，前端经本机引导接口自动登录）\n",
		tmind.AppName, tmind.Version, url, *data, tmind.MaskKey(srv.Token), filepath.Join(*data, "access-key.txt"))
	if meshRunning {
		fmt.Printf("Mesh 自动发现：监听 UDP %s（协议 TSG-DISCOVER/1 兼容）\n", meshAddr)
	} else {
		fmt.Printf("Mesh 自动发现：未启动（status 见 /api/mesh/status）\n")
	}
	if !*noBrowser && os.Getenv("TARS_MIND_NO_BROWSER") != "1" {
		go openBrowser(url)
	}
	httpSrv := &http.Server{Addr: *addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		cancel()
		srv.Mesh.Stop()
		_ = httpSrv.Close()
	}()
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "监听失败:", err)
		return 1
	}
	return 0
}

// ---------- Shell 直调：通过本机 TarsMind 的 MCP Server (/mcp) 执行工具 ----------

type toolCLI struct {
	server      string
	data        string
	token       string
	session     string
	jsonStr     string
	instruction string
	kv          map[string]string
	pos         []string
}

func defaultDataDir() string {
	if env := os.Getenv("TARS_MIND_DATA"); env != "" {
		return env
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".tarsmind")
}

func parseToolCLI(args []string) (*toolCLI, error) {
	o := &toolCLI{server: "http://127.0.0.1:18892", data: defaultDataDir(), kv: map[string]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s 缺少参数值", a)
			}
			i++
			return args[i], nil
		}
		var err error
		switch a {
		case "--server":
			o.server, err = next()
		case "--data":
			o.data, err = next()
		case "--token":
			o.token, err = next()
		case "--session":
			o.session, err = next()
		case "--snapshot":
			o.kv["snapshotId"], err = next()
		case "--instruction":
			o.instruction, err = next()
		case "--no-auto-rollback":
			o.kv["autoRollback"] = "false"
		case "--no-doc":
			o.kv["restoreDoc"] = "false"
		case "--goal":
			o.kv["goal"], err = next()
		case "--charter":
			o.kv["charter"], err = next()
		case "--ceo":
			o.kv["ceoAgentId"], err = next()
		case "--agents":
			var v string
			v, err = next()
			if err == nil {
				var list []string
				for _, x := range strings.Split(v, ",") {
					if x = strings.TrimSpace(x); x != "" {
						list = append(list, x)
					}
				}
				o.kv["agentIds"] = strings.Join(list, "\u0001")
			}
		case "--auto-approve":
			o.kv["autoApprove"] = "true"
		case "--auto-replan":
			o.kv["autoReplan"] = "true"
		case "--parallel":
			o.kv["parallel"], err = next()
		case "--mode":
			o.kv["mode"], err = next()
		case "--auto-continue":
			o.kv["autoContinue"] = "true"
		case "--max-cycles":
			o.kv["maxCycles"], err = next()
		case "--kind":
			o.kv["kind"], err = next()
		case "--name":
			o.kv["name"], err = next()
		case "--path":
			o.kv["path"], err = next()
		case "--content":
			o.kv["content"], err = next()
		case "--query":
			o.kv["query"], err = next()
		case "--top-k":
			o.kv["topK"], err = next()
		case "--text":
			o.kv["text"], err = next()
		case "--decision":
			o.kv["decisionId"], err = next()
		case "--task":
			o.kv["taskId"], err = next()
		case "--choice":
			o.kv["choice"], err = next()
		case "--note":
			o.kv["note"], err = next()
		case "--json":
			o.jsonStr, err = next()
		case "--project":
			o.kv["projectId"], err = next()
		case "--node":
			o.kv["nodeId"], err = next()
		case "--agent":
			o.kv["agentId"], err = next()
		case "--url":
			o.kv["url"], err = next()
		case "--arg":
			var kv string
			kv, err = next()
			if err == nil {
				idx := strings.Index(kv, "=")
				if idx <= 0 {
					return nil, fmt.Errorf("--arg 需要 key=value 格式: %s", kv)
				}
				o.kv[kv[:idx]] = kv[idx+1:]
			}
		default:
			if strings.HasPrefix(a, "--") {
				return nil, fmt.Errorf("未知选项: %s", a)
			}
			o.pos = append(o.pos, a)
		}
		if err != nil {
			return nil, err
		}
	}
	if o.token == "" {
		if b, err := os.ReadFile(filepath.Join(o.data, "access-key.txt")); err == nil {
			o.token = strings.TrimSpace(string(b))
		}
	}
	if o.token == "" {
		return nil, fmt.Errorf("未找到访问令牌：请用 --token 指定，或确认数据目录 %s 下存在 access-key.txt", o.data)
	}
	o.server = strings.TrimRight(o.server, "/")
	return o, nil
}

func cliRPC(o *toolCLI, method string, params interface{}) (string, bool, error) {
	return cliRPCTimeout(o, method, params, 255*time.Second)
}

func cliRPCTimeout(o *toolCLI, method string, params interface{}, timeout time.Duration) (string, bool, error) {
	payload, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, err := http.NewRequest(http.MethodPost, o.server+"/mcp", bytes.NewReader(payload))
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+o.token)
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return "", false, fmt.Errorf("连接 TarsMind 失败（%s）: %w", o.server, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != 200 {
		return "", false, fmt.Errorf("TarsMind HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var env struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return "", false, fmt.Errorf("响应解析失败: %w", err)
	}
	if env.Error != nil {
		return "", true, fmt.Errorf("%s", env.Error.Message)
	}
	var parts []string
	for _, c := range env.Result.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n"), env.Result.IsError, nil
}

func toolArgsFromCLI(o *toolCLI) map[string]interface{} {
	args := map[string]interface{}{}
	if o.jsonStr != "" {
		_ = json.Unmarshal([]byte(o.jsonStr), &args)
	}
	for k, v := range o.kv {
		if k == "agentIds" {
			parts := strings.Split(v, "\u0001")
			list := make([]interface{}, 0, len(parts))
			for _, p := range parts {
				if p != "" {
					list = append(list, p)
				}
			}
			args[k] = list
			continue
		}
		var parsed interface{}
		if json.Unmarshal([]byte(v), &parsed) == nil {
			args[k] = parsed
		} else {
			args[k] = v
		}
	}
	return args
}

func cmdTools(args []string) int {
	// tools 没有位置参数，借 parseToolCLI 解析选项并读取令牌。
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	payload, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]interface{}{}})
	req, _ := http.NewRequest(http.MethodPost, o.server+"/mcp", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+o.token)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer resp.Body.Close()
	var env struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"tools"`
		} `json:"result"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&env)
	for _, t := range env.Result.Tools {
		fmt.Printf("%-26s %s\n", t.Name, t.Description)
	}
	return 0
}

func cmdTool(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(o.pos) == 0 {
		fmt.Fprintln(os.Stderr, "用法: tarsmind tool <name> [--project ID] [--node ID] [--arg k=v ...] [--json JSON]")
		return 2
	}
	name := o.pos[0]
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": name, "arguments": toolArgsFromCLI(o)})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func cmdNodes(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if o.kv["projectId"] == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind nodes --project ID")
		return 2
	}
	argsMap := toolArgsFromCLI(o)
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": "tarsmind_nodes_list", "arguments": argsMap})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func cmdNodeRun(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if o.kv["projectId"] == "" || o.kv["nodeId"] == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind node-run --project ID --node ID")
		return 2
	}
	argsMap := toolArgsFromCLI(o)
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": "tarsmind_node_run", "arguments": argsMap})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func cmdAgentChat(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(o.pos) < 2 {
		fmt.Fprintln(os.Stderr, "用法: tarsmind agent-chat <agentId> <prompt...> [--session ID]")
		return 2
	}
	argsMap := toolArgsFromCLI(o)
	argsMap["agentId"] = o.pos[0]
	argsMap["prompt"] = strings.Join(o.pos[1:], " ")
	if o.session != "" {
		argsMap["sessionId"] = o.session
	}
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": "tarsmind_agent_chat", "arguments": argsMap})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func cmdMapTest(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if o.kv["projectId"] == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind map-test --project ID")
		return 2
	}
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": "tarsmind_map_test", "arguments": toolArgsFromCLI(o)})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func cmdSnapshots(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if o.kv["projectId"] == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind snapshots --project ID")
		return 2
	}
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": "tarsmind_map_snapshots", "arguments": toolArgsFromCLI(o)})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func cmdRollback(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if o.kv["projectId"] == "" || o.kv["snapshotId"] == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind rollback --project ID --snapshot ID [--no-doc]")
		return 2
	}
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": "tarsmind_map_rollback", "arguments": toolArgsFromCLI(o)})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func cmdOptimize(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if o.kv["projectId"] == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind optimize --project ID [--agent ID] [--instruction TEXT] [--no-auto-rollback]")
		return 2
	}
	argsMap := toolArgsFromCLI(o)
	if o.instruction != "" {
		argsMap["instruction"] = o.instruction
	} else if len(o.pos) > 0 {
		argsMap["instruction"] = strings.Join(o.pos, " ")
	}
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": "tarsmind_map_optimize", "arguments": argsMap})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

// cmdOrgSimple 统一处理 org 系列 MCP 工具调用（参数放子命令后，与其它 CLI 一致）。
func cmdOrgSimple(args []string, tool, label string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if o.kv["projectId"] == "" {
		fmt.Fprintln(os.Stderr, "用法: tarsmind "+label+" --project ID [其它选项]")
		return 2
	}
	argsMap := toolArgsFromCLI(o)
	if o.instruction != "" {
		argsMap["instruction"] = o.instruction
	}
	for _, k := range []string{"goal", "text", "choice", "decisionId", "taskId", "note", "charter", "ceoAgentId", "autoApprove", "autoReplan", "parallel", "mode", "autoContinue", "maxCycles", "kind", "name", "path", "content", "query", "topK"} {
		if v, ok := o.kv[k]; ok {
			switch k {
			case "autoApprove", "autoReplan", "autoContinue":
				argsMap[k] = strings.EqualFold(v, "true")
			case "parallel", "maxCycles", "topK":
				var n int
				if json.Unmarshal([]byte(v), &n) == nil {
					argsMap[k] = n
				}
			default:
				argsMap[k] = v
			}
		}
	}
	timeout := 255 * time.Second
	switch tool {
	case "tarsmind_org_cycle":
		timeout = 21 * time.Minute
	case "tarsmind_org_plan", "tarsmind_org_replan":
		timeout = 6 * time.Minute
	}
	text, isErr, err := cliRPCTimeout(o, "tools/call", map[string]interface{}{"name": tool, "arguments": argsMap}, timeout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func cmdOrgTaskUpdate(args []string) int {
	o, err := parseToolCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if o.kv["projectId"] == "" || o.kv["taskId"] == "" || o.jsonStr == "" {
		fmt.Fprintln(os.Stderr, `用法: tarsmind org-task-update --project ID --task ID --json '{"priority":1,"assigneeAgentId":"agt-..."}'`)
		return 2
	}
	var patch map[string]interface{}
	if err := json.Unmarshal([]byte(o.jsonStr), &patch); err != nil {
		fmt.Fprintln(os.Stderr, "--json 不是合法 JSON 对象:", err)
		return 2
	}
	argsMap := map[string]interface{}{"projectId": o.kv["projectId"], "taskId": o.kv["taskId"], "patch": patch}
	text, isErr, err := cliRPC(o, "tools/call", map[string]interface{}{"name": "tarsmind_org_task_update", "arguments": argsMap})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(text)
	if isErr {
		return 1
	}
	return 0
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return
		}
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

var _ = bytes.NewReader
var _ = io.EOF

func jsonMarshalIndent(v interface{}) ([]byte, error) { return json.MarshalIndent(v, "", "  ") }

// reorderArgs 允许位置参数写在选项之前（Go flag 默认遇到位置参数就停止解析）。
func reorderArgs(args []string, valueFlags map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			name := strings.TrimLeft(a, "-")
			if strings.Contains(name, "=") {
				flags = append(flags, a)
				continue
			}
			flags = append(flags, a)
			if valueFlags[name] && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}
