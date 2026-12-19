package tmind

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sampleContainer() *Container {
	mm := NewStoryMindmap("mm-1", "测试项目", "测试定位")
	return &Container{
		Doc: "# 标题\n\n第一段 [[n1]]\n\n- 列表项\n", DocVersion: 3,
		Mindmap: mm, Timeline: Timeline{Version: 2, Events: []TimelineEvent{
			{ID: "t1", Kind: "milestone", Title: "创建", Milestone: true, Done: true, Order: 0},
			{ID: "t2", Kind: "run", Title: "运行", Order: 1},
		}},
		Runs:        []RunRecord{{ID: "r1", NodeID: "n3", Status: "simulated", StartedAt: Now(), Output: "本地模拟"}},
		Attachments: map[string][]byte{"note.txt": []byte("附件内容")},
	}
}

func TestPackUnpackValidate(t *testing.T) {
	c := sampleContainer()
	data, err := Pack(c)
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	got, err := Unpack(data)
	if err != nil {
		t.Fatalf("unpack: %v", err)
	}
	info := GetInfo(got)
	if info.Format != FormatName || info.Nodes != 13 || info.Layers != 9 || info.Events != 2 || info.Runs != 1 || info.Attachments != 1 {
		t.Fatalf("unexpected info: %+v", info)
	}
	if got.DocVersion != 3 {
		t.Fatalf("docVersion lost: %d", got.DocVersion)
	}
	if string(got.Attachments["note.txt"]) != "附件内容" {
		t.Fatalf("attachment mismatch")
	}
	if err := Validate(got); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestValidateRejectsBadGraph(t *testing.T) {
	c := sampleContainer()
	c.Mindmap.Nodes = append(c.Mindmap.Nodes, Node{ID: "n99", ParentID: "ghost", Layer: 12})
	if err := Validate(c); err == nil || !strings.Contains(err.Error(), "层号越界") || !strings.Contains(err.Error(), "parentId 不存在") {
		t.Fatalf("expected graph errors, got %v", err)
	}
	c2 := sampleContainer()
	c2.Mindmap.Nodes[0].Layer = 9
	if err := Validate(c2); err == nil {
		t.Fatal("layer=9 should fail (max 9 layers)")
	}
}

func zipWith(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestUnpackRejectsZipSlipAndBomb(t *testing.T) {
	man, _ := json.Marshal(Manifest{Format: FormatName, FormatVersion: 1})
	bad := zipWith(t, map[string][]byte{"manifest.json": man, "../evil.txt": []byte("x")})
	if _, err := Unpack(bad); !errors.Is(err, ErrZipSlip) {
		t.Fatalf("expected zip slip error, got %v", err)
	}
	abs := zipWith(t, map[string][]byte{"manifest.json": man, "/etc/passwd": []byte("x")})
	if _, err := Unpack(abs); !errors.Is(err, ErrZipSlip) {
		t.Fatalf("expected abs path reject, got %v", err)
	}
	zeros := make([]byte, 4<<20)
	bomb := zipWith(t, map[string][]byte{"manifest.json": man, EntryDoc: zeros})
	if _, err := Unpack(bomb); !errors.Is(err, ErrBomb) {
		t.Fatalf("expected bomb reject, got %v", err)
	}
	notZip := []byte("not a zip")
	if _, err := Unpack(notZip); !errors.Is(err, ErrBadFormat) {
		t.Fatalf("expected bad format, got %v", err)
	}
}

func TestImportOldMindmapJSON(t *testing.T) {
	old := `{"schemaVersion":1,"id":"mm-old","name":"旧导图","positioning":"定位","version":4,"nodes":[{"id":"n1","title":"根","layer":0,"x":1,"y":2},{"id":"n2","parentId":"n1","title":"子","layer":1}],"edges":[{"from":"n1","to":"n2"}]}`
	mm, err := ImportMindmapJSON([]byte(old))
	if err != nil || len(mm.Nodes) != 2 || len(mm.Layers) != 9 || mm.Version != 4 {
		t.Fatalf("import failed: %v %+v", err, mm)
	}
	if mm.Nodes[0].Status != "pending" {
		t.Fatal("legacy node status not normalized")
	}
	if _, err := ImportMindmapJSON([]byte(`{"nodes":[]}`)); err == nil {
		t.Fatal("empty legacy mindmap should fail")
	}
}

func TestDocxExportImport(t *testing.T) {
	md := "# 一级标题\n\n正文段落\n\n## 二级标题\n\n- 项目一\n- 项目二\n\n> 引用\n"
	data, err := ExportDocx(md)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	back, err := ImportDocx(data)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	for _, want := range []string{"# 一级标题", "正文段落", "## 二级标题", "- 项目一", "> 引用"} {
		if !strings.Contains(back, want) {
			t.Fatalf("docx roundtrip missing %q in:\n%s", want, back)
		}
	}
	if _, err := ImportDocx([]byte("not zip")); err == nil {
		t.Fatal("bad docx should fail")
	}
}

// ---- server tests ----

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	srv, err := NewServer(dir, "tm_test_token_1234567890abcdef", "")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func do(t *testing.T, ts *httptest.Server, method, path, token, body string, hdr map[string]string) (int, map[string]interface{}) {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("X-TarsMind-Token", token)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]interface{}
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]interface{}{"raw": string(raw)}
	}
	return resp.StatusCode, out
}

const tok = "tm_test_token_1234567890abcdef"

func TestServerAuthAndProjects(t *testing.T) {
	_, ts := newTestServer(t)
	if code, _ := do(t, ts, "GET", "/api/projects", "", "", nil); code != 401 {
		t.Fatalf("unauthenticated should 401, got %d", code)
	}
	code, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"项目A","template":"story","positioning":"定位"}`, nil)
	if code != 201 {
		t.Fatalf("create project: %d %v", code, out)
	}
	pid := out["id"].(string)
	snap := out["snapshot"].(map[string]interface{})
	if snap["rev"].(float64) != 1 {
		t.Fatalf("unexpected rev: %v", snap["rev"])
	}
	// 文档更新 + 乐观锁冲突 409
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/doc", tok, `{"baseRev":1,"doc":"hello v2"}`, nil)
	if code != 200 || out["rev"].(float64) != 2 {
		t.Fatalf("doc update: %d %v", code, out)
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/doc", tok, `{"baseRev":1,"doc":"stale"}`, nil)
	if code != 409 || out["conflict"] != true {
		t.Fatalf("expected 409 conflict, got %d %v", code, out)
	}
	if code, _ := do(t, ts, "POST", "/api/projects/"+pid+"/doc", tok, `{"baseRev":2,"doc":"hello v3"}`, nil); code != 200 {
		t.Fatalf("doc v3 failed: %d", code)
	}
	// 修订历史与恢复
	code, out = do(t, ts, "GET", "/api/projects/"+pid, tok, "", nil)
	revs := out["snapshot"].(map[string]interface{})["revisions"].([]interface{})
	if len(revs) < 3 {
		t.Fatalf("expected revisions, got %d", len(revs))
	}
	code, _ = do(t, ts, "POST", "/api/projects/"+pid+"/revisions/2/restore", tok, `{}`, nil)
	if code != 200 {
		t.Fatalf("restore failed: %d", code)
	}
}

func TestGroupCommandsDriveCanvasBothWays(t *testing.T) {
	_, ts := newTestServer(t)
	_, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"群联动","template":"story"}`, nil)
	pid := out["id"].(string)
	code, out := do(t, ts, "POST", "/api/projects/"+pid+"/groups", tok, `{"name":"项目群","kind":"project","members":[{"id":"ag1","name":"写作智能体","kind":"agent","role":"agent"}]}`, nil)
	if code != 201 {
		t.Fatalf("create group: %d %v", code, out)
	}
	gid := out["group"].(map[string]interface{})["id"].(string)
	// 绑定节点到群
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/n5/patch", tok, `{"groupId":"`+gid+`"}`, nil)
	if code != 200 || out["node"].(map[string]interface{})["groupId"] != gid {
		t.Fatalf("bind node: %d %v", code, out)
	}
	// 群命令 /node -> 更新画布节点 + 群系统通知
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, `{"text":"/node n5 status=done"}`, nil)
	if code != 200 || out["ok"] != true {
		t.Fatalf("/node failed: %d %v", code, out)
	}
	_, snap := do(t, ts, "GET", "/api/projects/"+pid, tok, "", nil)
	nodes := snap["snapshot"].(map[string]interface{})["mindmap"].(map[string]interface{})["nodes"].([]interface{})
	var n5 map[string]interface{}
	for _, n := range nodes {
		m := n.(map[string]interface{})
		if m["id"] == "n5" {
			n5 = m
		}
	}
	if n5 == nil || n5["status"] != "done" {
		t.Fatalf("node n5 status not updated: %v", n5)
	}
	// /update + /run + /choice
	if code, out = do(t, ts, "POST", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, `{"text":"/update n5 新内容"}`, nil); out["ok"] != true {
		t.Fatalf("/update failed: %d %v", code, out)
	}
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, `{"text":"/run n9"}`, nil)
	if out["ok"] != true {
		t.Fatalf("/run failed: %d %v", code, out)
	}
	if code, out = do(t, ts, "POST", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, `{"text":"/choice n9 B 激进方案"}`, nil); out["ok"] != true {
		t.Fatalf("/choice failed: %d %v", code, out)
	}
	// 反方向：直接改节点状态 -> 群里出现系统通知
	do(t, ts, "POST", "/api/projects/"+pid+"/nodes/n5/patch", tok, `{"status":"blocked"}`, nil)
	_, msgs := do(t, ts, "GET", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, "", nil)
	list := msgs["messages"].([]interface{})
	foundSystem := false
	var lastSystem string
	for _, m := range list {
		mm := m.(map[string]interface{})
		if mm["kind"] == "system" {
			foundSystem = true
			if text, _ := mm["text"].(string); strings.Contains(text, "blocked") || strings.Contains(text, "状态") {
				lastSystem = text
			}
		}
	}
	if !foundSystem || lastSystem == "" {
		t.Fatalf("expected system notification about node update; got %v", list)
	}
	// 非法命令返回 ok=false 且记录错误
	if code, out = do(t, ts, "POST", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, `{"text":"/node nope status=done"}`, nil); out["ok"] != false || code != 200 {
		t.Fatalf("bad command should be rejected gracefully: %d %v", code, out)
	}
	// 运行节点并检查时间轴新增 run 事件
	if code, out = do(t, ts, "POST", "/api/projects/"+pid+"/nodes/n3/run", tok, `{}`, nil); code != 200 {
		t.Fatalf("run node: %d %v", code, out)
	}
	run := out["run"].(map[string]interface{})
	if run["status"] != "simulated" || out["simulated"] != true {
		t.Fatalf("local run must be honestly marked simulated: %v", run)
	}
}

func TestRoleGuardsInEmbeddedMode(t *testing.T) {
	srv, ts := newTestServer(t)
	srv.Mode = "gateway-embedded"
	_, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"权限","template":"story"}`, nil)
	pid := out["id"].(string)
	guest := map[string]string{"X-TarsMind-Role": "guest", "X-TarsMind-User": "u-guest", "X-TarsMind-Display": "访客"}
	verifier := map[string]string{"X-TarsMind-Role": "verifier", "X-TarsMind-User": "u-ver", "X-TarsMind-Display": "复核员"}
	_, g1 := do(t, ts, "POST", "/api/projects/"+pid+"/groups", tok, `{"name":"g"}`, guest)
	if g1["ok"] != false {
		// guest 能读但不能写项目：create group 需 CanWrite
	}
	code, _ := do(t, ts, "POST", "/api/projects/"+pid+"/doc", tok, `{"baseRev":1,"doc":"x"}`, guest)
	if code != 403 {
		t.Fatalf("guest write doc should 403, got %d", code)
	}
	code, _ = do(t, ts, "DELETE", "/api/projects/"+pid, tok, "", map[string]string{"X-TarsMind-Role": "user"})
	if code != 403 {
		t.Fatalf("user delete project should 403, got %d", code)
	}
	// verifier 只能把节点标记为 blocked / done
	_, g := do(t, ts, "POST", "/api/projects/"+pid+"/groups", tok, `{"name":"verify群"}`, map[string]string{"X-TarsMind-Role": "admin", "X-TarsMind-User": "u-adm"})
	if g["ok"] != true {
		t.Fatalf("admin create group failed: %v", g)
	}
	gid := g["group"].(map[string]interface{})["id"].(string)
	_, r1 := do(t, ts, "POST", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, `{"text":"/node n1 status=running"}`, verifier)
	if r1["ok"] != false {
		t.Fatalf("verifier should not set running: %v", r1)
	}
	_, r2 := do(t, ts, "POST", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, `{"text":"/node n1 status=blocked"}`, verifier)
	if r2["ok"] != true {
		t.Fatalf("verifier may set blocked: %v", r2)
	}
	_, r3 := do(t, ts, "POST", "/api/projects/"+pid+"/groups/"+gid+"/messages", tok, `{"text":"/run n1"}`, verifier)
	if r3["ok"] != false {
		t.Fatalf("verifier should not /run: %v", r3)
	}
	// 审计日志存在（仅 admin 可读）
	_, ad := do(t, ts, "GET", "/api/audit", tok, "", map[string]string{"X-TarsMind-Role": "admin", "X-TarsMind-User": "u-adm"})
	if ad["entries"] == nil {
		t.Fatalf("admin should read audit: %v", ad)
	}
	if code, _ := do(t, ts, "GET", "/api/audit", tok, "", verifier); code != 403 {
		t.Fatalf("verifier reading audit should 403, got %d", code)
	}
}

func TestConnectorsMaskKeyAndHonestProbe(t *testing.T) {
	_, ts := newTestServer(t)
	_, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"连接器","template":"story"}`, nil)
	pid := out["id"].(string)
	secret := "sk-super-secret-value-123456"
	code, out := do(t, ts, "POST", "/api/projects/"+pid+"/connectors", tok, `{"kind":"openai","name":"OpenAI 兼容","baseUrl":"http://127.0.0.1:1","apiKey":"`+secret+`"}`, nil)
	if code != 201 {
		t.Fatalf("save connector: %d %v", code, out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), secret) {
		t.Fatalf("raw api key leaked in response: %s", raw)
	}
	c := out["connector"].(map[string]interface{})
	if c["status"] != "configured" {
		t.Fatalf("new connector must stay configured, got %v", c["status"])
	}
	if !strings.Contains(c["keyMasked"].(string), "*") || c["keyMasked"] == secret {
		t.Fatalf("key not masked: %v", c["keyMasked"])
	}
	cid := c["id"].(string)
	_, pr := do(t, ts, "POST", "/api/projects/"+pid+"/connectors/"+cid+"/probe", tok, `{}`, nil)
	if pr["reachable"] != false {
		t.Fatalf("unreachable connector must report false: %v", pr)
	}
	// 用真实 HTTP mock 验证 reachable 判定
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer mock.Close()
	_, out = do(t, ts, "POST", "/api/projects/"+pid+"/connectors", tok, `{"kind":"openai","baseUrl":"`+mock.URL+`"}`, nil)
	cid2 := out["connector"].(map[string]interface{})["id"].(string)
	_, pr = do(t, ts, "POST", "/api/projects/"+pid+"/connectors/"+cid2+"/probe", tok, `{}`, nil)
	if pr["reachable"] != true {
		t.Fatalf("mock connector should be reachable: %v", pr)
	}
	// 列表中也不含明文密钥
	_, lst := do(t, ts, "GET", "/api/projects/"+pid+"/connectors", tok, "", nil)
	raw, _ = json.Marshal(lst)
	if strings.Contains(string(raw), secret) {
		t.Fatalf("raw api key leaked in list: %s", raw)
	}
}

func TestTimelineDragPersonasCatalogMCP(t *testing.T) {
	srv, ts := newTestServer(t)
	_, out := do(t, ts, "POST", "/api/projects", tok, `{"name":"时间轴","template":"story"}`, nil)
	pid := out["id"].(string)
	// 加一个心跳事件
	_, hb := do(t, ts, "POST", "/api/projects/"+pid+"/heartbeat", tok, `{"kind":"heartbeat","title":"设备上线","nodeId":"n3"}`, nil)
	if hb["ok"] != true {
		t.Fatalf("heartbeat failed: %v", hb)
	}
	_, snap := do(t, ts, "GET", "/api/projects/"+pid, tok, "", nil)
	events := snap["snapshot"].(map[string]interface{})["timeline"].(map[string]interface{})["events"].([]interface{})
	if len(events) != 3 {
		t.Fatalf("expected 3 timeline events, got %d", len(events))
	}
	rev := snap["snapshot"].(map[string]interface{})["rev"].(float64)
	// 拖动重排：把新事件拖到最前
	body, _ := json.Marshal(map[string]interface{}{"baseRev": int(rev), "ids": []string{events[2].(map[string]interface{})["id"].(string), "t1", "t2"}})
	code, out := do(t, ts, "POST", "/api/projects/"+pid+"/timeline/reorder", tok, string(body), nil)
	if code != 200 {
		t.Fatalf("reorder: %d %v", code, out)
	}
	evs := out["events"].([]interface{})
	if evs[0].(map[string]interface{})["title"] != "设备上线" || evs[0].(map[string]interface{})["order"].(float64) != 0 {
		t.Fatalf("reorder not applied: %v", evs)
	}
	// 过期的 baseRev -> 409
	if code, _ := do(t, ts, "POST", "/api/projects/"+pid+"/timeline/reorder", tok, string(body), nil); code != 409 {
		t.Fatalf("stale reorder should 409, got %d", code)
	}
	// 里程碑与时间点编辑
	code, out = do(t, ts, "PATCH", "/api/projects/"+pid+"/timeline/t2", tok, `{"milestone":true,"at":"2026-12-20T09:00:00Z"}`, nil)
	if code != 200 || out["event"].(map[string]interface{})["milestone"] != true {
		t.Fatalf("patch event: %d %v", code, out)
	}
	// 职业选择 + 导入网关职业
	code, out = do(t, ts, "POST", "/api/projects/"+pid+"/persona", tok, `{"personaId":"writer"}`, nil)
	if code != 200 || out["persona"].(map[string]interface{})["id"] != "writer" {
		t.Fatalf("select persona: %d %v", code, out)
	}
	code, out = do(t, ts, "POST", "/api/personas/import", tok, `{"source":"gateway","personas":[{"id":"hacker","name":"安全研究员","defaultModules":["editor"],"preferredProviders":["openai"]}]}`, nil)
	if code != 200 || out["added"].(float64) != 1 {
		t.Fatalf("persona import: %d %v", code, out)
	}
	// 系统目录 + system 节点 + MCP 受限工具调用
	_, cat := do(t, ts, "GET", "/api/catalog", tok, "", nil)
	if len(cat["systems"].([]interface{})) < 9 {
		t.Fatalf("catalog incomplete: %v", cat)
	}
	code, out = do(t, ts, "POST", "/api/mcp/call", tok, `{"tool":"tarsmind.tool.call","projectId":"`+pid+`","systemId":"timeline","function":"add-milestone","nodeId":"n1"}`, nil)
	if code != 200 || out["mode"] != "executed" {
		t.Fatalf("system invoke: %d %v", code, out)
	}
	code, out = do(t, ts, "POST", "/api/mcp/call", tok, `{"tool":"tarsmind.node.patch","projectId":"`+pid+`","nodeId":"n4","status":"done"}`, nil)
	if code != 200 || out["node"].(map[string]interface{})["status"] != "done" {
		t.Fatalf("mcp node patch: %d %v", code, out)
	}
	// 导出 .tmind 可被 CLI 同款库解包
	req, _ := http.NewRequest("GET", ts.URL+"/api/projects/"+pid+"/export.tmind", nil)
	req.Header.Set("X-TarsMind-Token", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	c, err := Unpack(raw)
	if err != nil || c.Mindmap.ID != pid || len(c.Mindmap.Nodes) != 13 {
		t.Fatalf("exported .tmind invalid: %v", err)
	}
	_ = srv
	// docx 导出
	dreq, _ := http.NewRequest("POST", ts.URL+"/api/projects/"+pid+"/docx/export", nil)
	dreq.Header.Set("X-TarsMind-Token", tok)
	dresp, err := http.DefaultClient.Do(dreq)
	if err != nil || dresp.StatusCode != 200 {
		t.Fatalf("docx export failed: %v %v", dresp.StatusCode, err)
	}
	docxBytes, _ := io.ReadAll(dresp.Body)
	dresp.Body.Close()
	if md, err := ImportDocx(docxBytes); err != nil || !strings.Contains(md, "时间轴") {
		t.Fatalf("docx export not readable: %v %v", err, md)
	}
}

func TestExportDocxAndConflictHelpers(t *testing.T) {
	if MaskKey("sk-1234567890abcdef") == "" || strings.Contains(MaskKey("sk-1234567890abcdef"), "7890") {
		t.Fatalf("mask leaked middle: %s", MaskKey("sk-1234567890abcdef"))
	}
	if RoleRank("global_admin") <= RoleRank("admin") || !CanAdmin("admin") || CanAdmin("user") || !CanWrite("agent") || CanWrite("guest") {
		t.Fatal("role ranking broken")
	}
}
