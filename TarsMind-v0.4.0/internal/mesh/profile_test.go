package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestProfileSignVerifyAndTamper(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := &Profile{NodeID: "node-a", AgentID: "gateway", Nickname: "王老板", Role: RoleOwner, UpdatedAt: time.Now().Unix()}
	if err := p.Sign(priv); err != nil {
		t.Fatal(err)
	}
	if err := VerifyProfile(pub, p); err != nil {
		t.Fatalf("合法 Profile 应通过: %v", err)
	}
	p.Nickname = "篡改"
	if err := VerifyProfile(pub, p); err == nil {
		t.Fatal("篡改昵称后应拒绝")
	}
	p.Nickname = "王老板"
	if err := VerifyProfile(pub, &Profile{Nickname: "x", Role: RoleMember}); err == nil {
		t.Fatal("没有签名的 Profile 应拒绝")
	}
}

func TestProfileDiscoveryCarriesNicknameAndRole(t *testing.T) {
	self := testCard(t, "self", "gateway")
	peerPub, peerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	peer := &Card{NodeID: "peer", AgentID: "gateway", Level: LevelRead, PubKey: peerPub, IssuedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := peer.Sign(peerPriv); err != nil {
		t.Fatal(err)
	}
	profile := &Profile{NodeID: peer.NodeID, AgentID: peer.AgentID, Nickname: "小李", Role: RoleMember, UpdatedAt: time.Now().Unix()}
	if err := profile.Sign(peerPriv); err != nil {
		t.Fatal(err)
	}
	d, err := NewDiscoverer(DiscoveryOptions{Port: 0, Self: self, Auto: false})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	packet, _ := marshalDiscoveryForTest(peer, profile)
	if err := d.Observe(packet, nil); err != nil {
		t.Fatal(err)
	}
	peers := d.Peers()
	if len(peers) != 1 || peers[0].Nickname != "小李" || peers[0].Role != RoleMember || !peers[0].ProfileValid {
		t.Fatalf("发现列表未带出签名身份: %+v", peers)
	}
	profile.Nickname = "冒充"
	packet, _ = marshalDiscoveryForTest(peer, profile)
	if err := d.Observe(packet, nil); err != nil {
		t.Fatal(err)
	}
	peers = d.Peers()
	if peers[0].ProfileValid || peers[0].Nickname == "冒充" {
		t.Fatal("签名被改后不应把冒充昵称标为有效")
	}
}

func marshalDiscoveryForTest(c *Card, p *Profile) ([]byte, error) {
	return json.Marshal(discoveryPacket{Magic: DiscoveryMagic, Card: *c, Profile: p, SentAt: time.Now().Unix()})
}

func TestTeamWireRejectsOversizeAndNonPrivate(t *testing.T) {
	self := testCard(t, "self", "gateway")
	d, err := NewDiscoverer(DiscoveryOptions{Port: 0, Self: self, Auto: false})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.SendTeam("8.8.8.8:18891", []byte("{}")); err == nil {
		t.Fatal("公网地址必须拒绝")
	}
	if err := d.SendTeam("127.0.0.1:18891", make([]byte, discoveryMaxPacket)); err == nil {
		t.Fatal("超大团队消息必须拒绝")
	}
}

func TestSendTeamDeliversOverUDP(t *testing.T) {
	selfA := testCard(t, "a", "gateway")
	selfB := testCard(t, "b", "gateway")
	a, err := NewDiscoverer(DiscoveryOptions{Port: 0, Self: selfA, Auto: false})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := NewDiscoverer(DiscoveryOptions{Port: 0, Self: selfB, Auto: false})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	got := make(chan []byte, 1)
	b.onMessage = func(p []byte, _ net.Addr) { got <- p }
	gotTask := make(chan []byte, 1)
	b.onTask = func(p []byte, _ net.Addr) { gotTask <- p }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)
	addr := b.Addr()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SendTeam("127.0.0.1:"+port, []byte(`{"id":"team-1"}`)); err != nil {
		t.Fatal(err)
	}
	// v5.5.89：派工单走同一条 socket，但协议标记不同，不能串到团队通知里。
	if err := a.SendTask("127.0.0.1:"+port, []byte(`{"id":"task-1"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-gotTask:
		if string(p) != `{"id":"task-1"}` {
			t.Fatalf("收到的派工单不完整: %q", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("派工单没有通过 UDP 送达")
	}
	if err := a.SendTask("8.8.8.8:18891", []byte(`{}`)); err == nil {
		t.Fatal("派工单发往公网必须拒绝")
	}
	select {
	case p := <-got:
		if len(p) != len(`{"id":"team-1"}`) {
			t.Fatalf("收到的团队消息不完整: %q", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("团队消息没有通过 UDP 送达")
	}
	select {
	case <-gotTask:
		t.Fatal("团队通知不应进派工单回调")
	case <-time.After(100 * time.Millisecond):
	}
}
