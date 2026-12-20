package mesh

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func makeCard(t *testing.T, node, agent string, level int, priv ed25519.PrivateKey, now time.Time) *Card {
	t.Helper()
	c := &Card{NodeID: node, AgentID: agent, Level: level, PubKey: nil,
		Endpoint: "http://127.0.0.1:8787", Caps: []string{"read"},
		IssuedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := c.Sign(priv); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCardSignVerify(t *testing.T) {
	_, priv := newKey(t)
	c := makeCard(t, "node-a", "agent-a", LevelExecute, priv, time.Now())
	if err := c.Verify(); err != nil {
		t.Fatalf("verify: %v", err)
	}
	// 篡改等级后签名必须失效
	c.Level = LevelAdmin
	if err := c.Verify(); err == nil {
		t.Fatal("篡改后仍通过验签")
	}
}

func TestCardExpired(t *testing.T) {
	_, priv := newKey(t)
	c := makeCard(t, "n", "a", LevelRead, priv, time.Now().Add(-2*time.Hour))
	if !c.Expired(time.Now()) {
		t.Fatal("过期卡未被识别")
	}
}

func TestHubRegisterAndAccept(t *testing.T) {
	now := time.Now()
	_, privA := newKey(t)
	_, privB := newKey(t)
	cardA := makeCard(t, "node-a", "agent-a", LevelExecute, privA, now)
	cardB := makeCard(t, "node-b", "agent-b", LevelExecute, privB, now)

	h := NewHub()
	h.Now = func() time.Time { return now }
	if err := h.Register(cardA); err != nil {
		t.Fatal(err)
	}
	if err := h.Register(cardB); err != nil {
		t.Fatal(err)
	}
	if len(h.Members()) != 2 {
		t.Fatalf("members=%d", len(h.Members()))
	}

	payload := []byte(`{"task":"read-status"}`)
	env := &Envelope{ID: "env-1", FromNode: "node-a", FromAgent: "agent-a",
		ToNode: "node-b", Level: LevelRead, PayloadHash: HashPayload(payload),
		Deadline: now.Add(time.Minute), Nonce: "nonce-1"}
	if err := SignEnvelope(privA, env); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Accept(env, payload); err != nil {
		t.Fatalf("accept: %v", err)
	}
	// 重放必须拒绝
	if _, err := h.Accept(env, payload); err == nil {
		t.Fatal("重放未被拒绝")
	}
}

func TestHubRejects(t *testing.T) {
	now := time.Now()
	_, privA := newKey(t)
	_, privB := newKey(t)
	cardA := makeCard(t, "node-a", "agent-a", LevelRead, privA, now)
	cardB := makeCard(t, "node-b", "agent-b", LevelRead, privB, now)
	h := NewHub()
	h.Now = func() time.Time { return now }
	_ = h.Register(cardA)
	_ = h.Register(cardB)

	payload := []byte("x")
	cases := []struct {
		name string
		env  *Envelope
	}{
		{"无签名", &Envelope{ID: "1", FromNode: "node-a", FromAgent: "agent-a", ToNode: "node-b", Level: LevelRead, PayloadHash: HashPayload(payload), Deadline: now.Add(time.Minute), Nonce: "n1"}},
		{"过期", &Envelope{ID: "2", FromNode: "node-a", FromAgent: "agent-a", ToNode: "node-b", Level: LevelRead, Deadline: now.Add(-time.Minute), Nonce: "n2"}},
		{"等级不足", &Envelope{ID: "3", FromNode: "node-a", FromAgent: "agent-a", ToNode: "node-b", Level: LevelExecute, Deadline: now.Add(time.Minute), Nonce: "n3"}},
		{"哈希不符", &Envelope{ID: "4", FromNode: "node-a", FromAgent: "agent-a", ToNode: "node-b", Level: LevelRead, PayloadHash: "deadbeef", Deadline: now.Add(time.Minute), Nonce: "n4"}},
	}
	for _, c := range cases {
		if c.name != "无签名" && c.name != "过期" {
			if err := SignEnvelope(privA, c.env); err != nil {
				t.Fatal(err)
			}
		}
		if c.name == "无签名" {
			if err := SignEnvelope(privB, c.env); err != nil { // 用错误的私钥签
				t.Fatal(err)
			}
		}
		if _, err := h.Accept(c.env, payload); err == nil {
			t.Errorf("%s：未被拒绝", c.name)
		}
	}
}

func TestEnvelopeDeadlineAndNonceRequired(t *testing.T) {
	now := time.Now()
	_, priv := newKey(t)
	card := makeCard(t, "n", "a", LevelExecute, priv, now)
	h := NewHub()
	h.Now = func() time.Time { return now }
	_ = h.Register(card)
	env := &Envelope{ID: "", Nonce: "", FromNode: "n", FromAgent: "a", ToNode: "n", Level: LevelRead, Deadline: now.Add(time.Minute)}
	_ = SignEnvelope(priv, env)
	if _, err := h.Accept(env, nil); err == nil {
		t.Fatal("空 id/nonce 未被拒绝")
	}
}
