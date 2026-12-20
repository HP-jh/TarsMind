package mesh

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net"
	"testing"
	"time"
)

func testCard(t *testing.T, node, agent string) *Card {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	c := &Card{
		NodeID: node, AgentID: agent, Level: LevelRead,
		PubKey: pub, IssuedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	if err := c.Sign(priv); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDiscovererObservesTrustedPeerOnlyAfterTrust(t *testing.T) {
	self := testCard(t, "self", "gateway")
	peer := testCard(t, "peer", "gateway")
	d, err := NewDiscoverer(DiscoveryOptions{Port: 0, Self: self, Auto: false})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var callbacks int
	d.onPeer = func(Peer) { callbacks++ }

	packet, err := json.Marshal(discoveryPacket{Magic: DiscoveryMagic, Card: *peer, SentAt: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	from := &net.UDPAddr{IP: net.ParseIP("192.168.1.8"), Port: 18891}
	if err := d.Observe(packet, from); err != nil {
		t.Fatal(err)
	}
	if got := d.Peers(); len(got) != 1 {
		t.Fatalf("未信任设备应能被发现，peers=%d", len(got))
	} else if got[0].Trusted {
		t.Fatal("未点信任前不应标记 trusted")
	}
	if callbacks != 0 {
		t.Fatalf("未信任设备不应触发登记回调，got=%d", callbacks)
	}

	d.SetTrusted([]string{peer.Fingerprint()})
	if got := d.Peers(); len(got) != 1 || !got[0].Trusted {
		t.Fatal("信任后列表应同步 trusted")
	}
	// 下一次信标才触发回调（SetTrusted 不追溯触发，避免重复登记）。
	if err := d.Observe(packet, from); err != nil {
		t.Fatal(err)
	}
	if callbacks != 1 {
		t.Fatalf("信任设备应触发一次回调，got=%d", callbacks)
	}
}

func TestDiscovererRejectsTamperedAndSelf(t *testing.T) {
	self := testCard(t, "self", "gateway")
	d, err := NewDiscoverer(DiscoveryOptions{Port: 0, Self: self, Auto: false})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	selfPacket, _ := json.Marshal(discoveryPacket{Magic: DiscoveryMagic, Card: *self, SentAt: time.Now().Unix()})
	if err := d.Observe(selfPacket, nil); err != nil {
		t.Fatal(err)
	}
	if len(d.Peers()) != 0 {
		t.Fatal("不应把本机加入发现列表")
	}

	peer := testCard(t, "peer", "gateway")
	peer.NodeID = "tampered"
	packet, _ := json.Marshal(discoveryPacket{Magic: DiscoveryMagic, Card: *peer, SentAt: time.Now().Unix()})
	if err := d.Observe(packet, nil); err == nil {
		t.Fatal("篡改后的能力卡必须拒收")
	}
}

func TestDiscovererExpiresPeers(t *testing.T) {
	self := testCard(t, "self", "gateway")
	d, err := NewDiscoverer(DiscoveryOptions{Port: 0, Self: self, Auto: false, TTL: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	base := time.Now()
	d.now = func() time.Time { return base }

	peer := testCard(t, "peer", "gateway")
	packet, _ := json.Marshal(discoveryPacket{Magic: DiscoveryMagic, Card: *peer, SentAt: base.Unix()})
	if err := d.Observe(packet, nil); err != nil {
		t.Fatal(err)
	}
	if len(d.Peers()) != 1 {
		t.Fatal("刚发现的设备应在列表里")
	}
	d.now = func() time.Time { return base.Add(2 * time.Second) }
	if len(d.Peers()) != 0 {
		t.Fatal("超过 TTL 的设备应被清理")
	}
}

func TestFingerprintIsPubkeyBased(t *testing.T) {
	c := testCard(t, "node-a", "gateway")
	fp := c.Fingerprint()
	if len(fp) != 16 {
		t.Fatalf("指纹应为 16 个十六进制字符，got %q", fp)
	}
	c.NodeID = "node-b"
	if c.Fingerprint() != fp {
		t.Fatal("指纹不能随可改的 NodeID 变化")
	}
}
