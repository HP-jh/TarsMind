package tmind

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HP-jh/TarsMind/internal/mesh"
)

func getMeshCard(t *testing.T, ts *httptest.Server, token string) mesh.Card {
	t.Helper()
	req, _ := http.NewRequest("GET", ts.URL+"/api/mesh/card", nil)
	req.Header.Set("X-TarsMind-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("get mesh card status %d: %s", resp.StatusCode, raw)
	}
	var card mesh.Card
	if err := json.Unmarshal(raw, &card); err != nil {
		t.Fatalf("decode card: %v (%s)", err, raw)
	}
	return card
}

func TestMeshHTTPLifecycleAndTrust(t *testing.T) {
	srvA, tsA := newTestServer(t)
	_, tsB := newTestServer(t)

	cardA := getMeshCard(t, tsA, tok)
	if cardA.NodeID == "" || !strings.HasPrefix(cardA.NodeID, "tm-") || cardA.AgentID != "tarsmind" {
		t.Fatalf("unexpected own card: %+v", cardA)
	}
	if cardA.Level != mesh.LevelExecute {
		t.Fatalf("default level should be execute(3), got %d", cardA.Level)
	}
	if err := cardA.VerifyWithPolicy(false); err != nil {
		t.Fatalf("own card dual-sign invalid: %v", err)
	}
	if err := cardA.VerifyWithPolicy(true); err != nil {
		t.Fatalf("own card should pass PQ policy: %v", err)
	}
	if cardA.Fingerprint() == "" || cardA.PQ == nil {
		t.Fatalf("card missing fingerprint/PQ fields: %+v", cardA)
	}
	// key 持久化：再取一次指纹必须一致
	if again := getMeshCard(t, tsA, tok); again.Fingerprint() != cardA.Fingerprint() {
		t.Fatalf("fingerprint changed across reloads: %s vs %s", again.Fingerprint(), cardA.Fingerprint())
	}

	// status
	code, out := do(t, tsA, "GET", "/api/mesh/status", tok, "", nil)
	if code != 200 || out["enabled"] != true || out["autoDiscover"] != true {
		t.Fatalf("mesh status: %d %v", code, out)
	}
	local := out["local"].(map[string]interface{})
	if local["fingerprint"] != cardA.Fingerprint() {
		t.Fatalf("status fingerprint mismatch: %v", local)
	}
	if out["members"].(float64) < 1 {
		t.Fatalf("own card should be registered as member: %v", out["members"])
	}
	proto := out["protocol"].(map[string]interface{})
	if proto["discover"] != mesh.DiscoveryMagic {
		t.Fatalf("discovery protocol mismatch: %v", proto)
	}

	// profile + owner pinning
	code, out = do(t, tsA, "POST", "/api/mesh/profile", tok, `{"nickname":"星仔","role":"owner"}`, nil)
	if code != 200 || out["ok"] != true || out["role"] != "owner" {
		t.Fatalf("profile update: %d %v", code, out)
	}
	code, out = do(t, tsA, "GET", "/api/mesh/profile", tok, "", nil)
	if code != 200 || out["nickname"] != "星仔" || out["ownerFingerprint"] != cardA.Fingerprint() || out["canNotify"] != true {
		t.Fatalf("profile get: %d %v", code, out)
	}

	// access key: 明文只返回一次
	code, out = do(t, tsA, "POST", "/api/mesh/access-key", tok, `{}`, nil)
	if code != 200 || out["accessKey"] == nil || len(out["accessKey"].(string)) < 20 {
		t.Fatalf("generate access key: %d %v", code, out)
	}
	key := out["accessKey"].(string)
	if len(out["hint"].(string)) != 6 {
		t.Fatalf("hint should be 6 chars: %v", out["hint"])
	}
	code, out = do(t, tsA, "POST", "/api/mesh/access-key", tok, `{}`, nil)
	if code != 200 || out["alreadySet"] != true || out["accessKey"] != nil {
		t.Fatalf("access key should not be returned twice: %d %v", code, out)
	}

	cardB := getMeshCard(t, tsB, tok)
	bodyNoKey, _ := json.Marshal(map[string]interface{}{"card": cardB})
	if code, _ := do(t, tsA, "POST", "/api/mesh/trust", tok, string(bodyNoKey), nil); code != 403 {
		t.Fatalf("trust without key should 403, got %d", code)
	}
	bodyWrong, _ := json.Marshal(map[string]interface{}{"card": cardB, "accessKey": "wrong-key"})
	if code, _ := do(t, tsA, "POST", "/api/mesh/trust", tok, string(bodyWrong), nil); code != 403 {
		t.Fatalf("trust with wrong key should 403, got %d", code)
	}

	// 篡改后的卡必须拒收
	tampered := cardB
	tampered.NodeID = "tm-evil"
	bodyTampered, _ := json.Marshal(map[string]interface{}{"card": tampered, "accessKey": key})
	if code, out := do(t, tsA, "POST", "/api/mesh/trust", tok, string(bodyTampered), nil); code != 403 {
		t.Fatalf("tampered card should 403: %d %v", code, out)
	}

	// 过期卡也必须拒收
	expired := cardB
	expired.IssuedAt = time.Now().Add(-48 * time.Hour)
	expired.ExpiresAt = time.Now().Add(-24 * time.Hour)
	// 过期卡签名已失效，直接构造一个合法签名但时间过期的卡由 card.Verify 也会拦截
	bodyExpired, _ := json.Marshal(map[string]interface{}{"card": expired, "accessKey": key})
	if code, _ := do(t, tsA, "POST", "/api/mesh/trust", tok, string(bodyExpired), nil); code != 403 {
		t.Fatalf("expired card should 403, got %d", code)
	}

	// 正确密钥 + 合法卡
	bodyOK, _ := json.Marshal(map[string]interface{}{"card": cardB, "accessKey": key})
	code, out = do(t, tsA, "POST", "/api/mesh/trust", tok, string(bodyOK), nil)
	if code != 200 || out["ok"] != true || out["fingerprint"] != cardB.Fingerprint() {
		t.Fatalf("trust valid card: %d %v", code, out)
	}
	code, out = do(t, tsA, "GET", "/api/mesh/members", tok, "", nil)
	if code != 200 || int(out["count"].(float64)) < 2 {
		t.Fatalf("members should include peer: %d %v", code, out)
	}

	// 未启动发现器时 scan 应明确 503，而不是假装成功
	if code, _ := do(t, tsA, "POST", "/api/mesh/discover/scan", tok, `{}`, nil); code != http.StatusServiceUnavailable {
		t.Fatalf("scan before discovery start should 503, got %d", code)
	}
	// discover 视图不崩且带 local
	code, out = do(t, tsA, "GET", "/api/mesh/discover", tok, "", nil)
	if code != 200 || out["local"].(map[string]interface{})["fingerprint"] != cardA.Fingerprint() {
		t.Fatalf("discover view: %d %v", code, out)
	}

	// 审计里应有 trust 与 access_key 事件
	if n := len(srvA.Store.AuditLog(200)); n == 0 {
		t.Fatalf("expected mesh audit events")
	}
}

func TestMeshTeamMessageAcceptance(t *testing.T) {
	srvA, tsA := newTestServer(t)
	srvB, tsB := newTestServer(t)
	cardA := getMeshCard(t, tsA, tok)
	cardB := getMeshCard(t, tsB, tok)

	// A 信任 B
	if err := srvA.Mesh.hubRef().Register(&cardB); err != nil {
		t.Fatal(err)
	}
	// B 设为老板
	if code, _ := do(t, tsB, "POST", "/api/mesh/profile", tok, `{"nickname":"老板B","role":"owner"}`, nil); code != 200 {
		t.Fatalf("set B owner failed: %d", code)
	}
	privB, err := srvB.Mesh.loadKey()
	if err != nil {
		t.Fatal(err)
	}
	mkMsg := func(text, role, fromFP string) meshTeamMessage {
		msg := meshTeamMessage{
			ID: newMeshTaskID(), FromNode: cardB.NodeID, FromAgent: cardB.AgentID,
			FromNickname: "老板B", FromRole: role, FromFingerprint: fromFP,
			Text: text, SentAt: time.Now().Unix(),
		}
		if err := signTeamMessage(privB, &msg); err != nil {
			t.Fatal(err)
		}
		return msg
	}

	msg := mkMsg("今晚八点全员同步", mesh.RoleOwner, cardB.Fingerprint())
	if err := srvA.Mesh.teamAcceptMessage(msg); err != nil {
		t.Fatalf("valid team message rejected: %v", err)
	}
	if err := srvA.Mesh.teamAcceptMessage(msg); err != nil {
		t.Fatalf("duplicate should be swallowed: %v", err)
	}
	code, out := do(t, tsA, "GET", "/api/mesh/inbox", tok, "", nil)
	if code != 200 || int(out["count"].(float64)) != 1 || int(out["unread"].(float64)) != 1 {
		t.Fatalf("inbox after accept: %d %v", code, out)
	}

	// 篡改正文必须失败
	tampered := msg
	tampered.ID = newMeshTaskID()
	tampered.Text = "被改过的通知"
	if err := srvA.Mesh.teamAcceptMessage(tampered); err == nil {
		t.Fatal("tampered team message must be rejected")
	}
	// 普通成员不能发全员通知
	memberMsg := mkMsg("我只是员工", mesh.RoleMember, cardB.Fingerprint())
	if err := srvA.Mesh.teamAcceptMessage(memberMsg); err == nil || !strings.Contains(err.Error(), "老板或管理员") {
		t.Fatalf("member role should be rejected, got %v", err)
	}
	// 钉住老板指纹后，别的设备不可冒充
	_ = srvA.Mesh.setConfig(func(c *meshConfig) { c.OwnerFingerprint = "someone-else" })
	msg2 := mkMsg("冒充老板", mesh.RoleOwner, cardB.Fingerprint())
	if err := srvA.Mesh.teamAcceptMessage(msg2); err == nil || !strings.Contains(err.Error(), "老板设备") {
		t.Fatalf("unpinned sender should be rejected, got %v", err)
	}
	_ = srvA.Mesh.setConfig(func(c *meshConfig) { c.OwnerFingerprint = "" })

	// 标已读
	code, out = do(t, tsA, "POST", "/api/mesh/inbox/read", tok, `{"ids":[]}`, nil)
	if code != 200 || out["unread"].(float64) != 0 {
		t.Fatalf("mark read: %d %v", code, out)
	}
	_ = cardA
}

func TestMeshTaskRoundTrip(t *testing.T) {
	srvA, tsA := newTestServer(t)
	srvB, tsB := newTestServer(t)
	cardA := getMeshCard(t, tsA, tok)
	cardB := getMeshCard(t, tsB, tok)

	if code, _ := do(t, tsA, "POST", "/api/mesh/profile", tok, `{"nickname":"派工A","role":"owner"}`, nil); code != 200 {
		t.Fatalf("set A owner failed: %d", code)
	}
	if err := srvB.Mesh.hubRef().Register(&cardA); err != nil {
		t.Fatal(err)
	}
	if err := srvA.Mesh.hubRef().Register(&cardB); err != nil {
		t.Fatal(err)
	}
	privA, _ := srvA.Mesh.loadKey()
	privB, _ := srvB.Mesh.loadKey()

	dispatch := meshTask{
		ID: newMeshTaskID(), MsgID: newMeshTaskID(), Kind: "dispatch",
		Title: "整理今日会话摘要", Detail: "按项目归并，输出三条结论", State: taskAssigned,
		FromNode: cardA.NodeID, FromNick: "派工A", FromRole: mesh.RoleOwner, FromFP: cardA.Fingerprint(),
		ToNode: cardB.NodeID, ToNick: "员工B", ToFP: cardB.Fingerprint(),
		SentAt: time.Now().Unix(),
	}
	if err := signMeshTask(privA, &dispatch); err != nil {
		t.Fatal(err)
	}
	// 派给别的设备的工单不能收
	foreign := dispatch
	foreign.ID = newMeshTaskID()
	foreign.MsgID = newMeshTaskID()
	foreign.ToFP = "not-this-machine"
	if err := signMeshTask(privA, &foreign); err != nil {
		t.Fatal(err)
	}
	if err := srvB.Mesh.taskAcceptMessage(foreign); err == nil {
		t.Fatal("dispatch to another machine must be rejected")
	}
	// 超时工单不能收
	stale := dispatch
	stale.ID = newMeshTaskID()
	stale.MsgID = newMeshTaskID()
	stale.SentAt = time.Now().Add(-time.Hour).Unix()
	if err := signMeshTask(privA, &stale); err != nil {
		t.Fatal(err)
	}
	if err := srvB.Mesh.taskAcceptMessage(stale); err == nil {
		t.Fatal("stale dispatch must be rejected")
	}

	if err := srvB.Mesh.taskAcceptMessage(dispatch); err != nil {
		t.Fatalf("valid dispatch rejected: %v", err)
	}
	if err := srvB.Mesh.taskAcceptMessage(dispatch); err != nil {
		t.Fatalf("duplicate dispatch should be swallowed: %v", err)
	}
	code, out := do(t, tsB, "GET", "/api/mesh/tasks", tok, "", nil)
	if code != 200 || int(out["counts"].(map[string]interface{})[taskAssigned].(float64)) != 1 {
		t.Fatalf("B tasks after dispatch: %d %v", code, out)
	}
	if out["canDispatch"] != false {
		t.Fatalf("member should not be able to dispatch: %v", out)
	}

	// A 记账本机派出
	if seq := srvA.Mesh.taskAppendDispatch(dispatch); seq <= 0 {
		t.Fatalf("append outbound dispatch failed: %d", seq)
	}

	// B 回执（sender 必须是 B，接收方是 A）
	receipt := meshTask{
		ID: dispatch.ID, MsgID: newMeshTaskID(), Kind: "receipt",
		Title: dispatch.Title, Detail: dispatch.Detail, State: taskWaiting, Text: "已完成，结果在收件箱",
		FromNode: cardB.NodeID, FromNick: "员工B", FromRole: mesh.RoleMember, FromFP: cardB.Fingerprint(),
		ToNode: cardA.NodeID, ToNick: "派工A", ToFP: cardA.Fingerprint(),
		SentAt: time.Now().Unix(),
	}
	if err := signMeshTask(privB, &receipt); err != nil {
		t.Fatal(err)
	}
	if err := srvA.Mesh.taskAcceptMessage(receipt); err != nil {
		t.Fatalf("receipt rejected by dispatcher: %v", err)
	}
	if err := srvA.Mesh.taskAcceptMessage(receipt); err != nil {
		t.Fatalf("duplicate receipt should be swallowed: %v", err)
	}
	_, out = do(t, tsA, "GET", "/api/mesh/tasks", tok, "", nil)
	if out["counts"].(map[string]interface{})[taskWaiting].(float64) != 1 {
		t.Fatalf("A task should be waiting after receipt: %v", out)
	}

	// A 验收通过，B 收到结果
	verdict := meshTask{
		ID: dispatch.ID, MsgID: newMeshTaskID(), Kind: "verdict",
		Title: dispatch.Title, Detail: dispatch.Detail, State: taskDone, Text: "验收通过",
		FromNode: cardA.NodeID, FromNick: "派工A", FromRole: mesh.RoleOwner, FromFP: cardA.Fingerprint(),
		ToNode: cardB.NodeID, ToNick: "员工B", ToFP: cardB.Fingerprint(),
		SentAt: time.Now().Unix(),
	}
	if err := signMeshTask(privA, &verdict); err != nil {
		t.Fatal(err)
	}
	if err := srvB.Mesh.taskAcceptMessage(verdict); err != nil {
		t.Fatalf("verdict rejected by worker: %v", err)
	}
	_, out = do(t, tsB, "GET", "/api/mesh/tasks", tok, "", nil)
	if out["counts"].(map[string]interface{})[taskDone].(float64) != 1 {
		t.Fatalf("B task should be done after verdict: %v", out)
	}

	// 伪造回执：用 B 的钥匙但声称任务是别的、或直接从非目标设备发来
	forged := receipt
	forged.MsgID = newMeshTaskID()
	forged.FromFP = cardA.Fingerprint()
	if err := signMeshTask(privB, &forged); err != nil {
		t.Fatal(err)
	}
	if err := srvA.Mesh.taskAcceptMessage(forged); err == nil {
		t.Fatal("forged receipt must be rejected")
	}
}

func TestMeshDiscoveryWorkerStartsAndStops(t *testing.T) {
	srv, ts := newTestServer(t)
	// 选一个空闲 UDP 端口
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	_ = probe.Close()
	if err := srv.Mesh.SetDiscoveryPort(port); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go srv.Mesh.Start(ctx)
	ok, addr := srv.Mesh.WaitDiscovery(2 * time.Second)
	if !ok {
		t.Fatalf("mesh discovery did not start: %s", srv.Mesh.discoveryError())
	}
	if !strings.Contains(addr, "188") && !strings.Contains(addr, ":") {
		t.Fatalf("unexpected discovery addr: %s", addr)
	}
	code, out := do(t, ts, "GET", "/api/mesh/status", tok, "", nil)
	if code != 200 {
		t.Fatalf("status: %d %v", code, out)
	}
	disc := out["discovery"].(map[string]interface{})
	if disc["running"] != true || disc["addr"] != addr {
		t.Fatalf("status discovery mismatch: %v", disc)
	}
	code, _ = do(t, ts, "POST", "/api/mesh/discover/scan", tok, `{}`, nil)
	if code != 200 {
		t.Fatalf("scan while discovery running should 200, got %d", code)
	}
	cancel()
	srv.Mesh.Stop()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if running, _ := srv.Mesh.discoverySnapshot(); !running {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("mesh discovery did not stop after cancel")
}
