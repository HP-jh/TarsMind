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
