package mesh

// mesh_pq_test.go：能力卡与任务信封的 Ed25519 + ML-DSA 双签口径。

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/HP-jh/TarsMind/internal/pqsign"
)

func testKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	seed, _, err := pqsign.GenerateKey(pqsign.AlgMLDSA65)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, seed
}

func TestCardDualVerifies(t *testing.T) {
	_, priv, seed := testKeyPair(t)
	c := &Card{NodeID: "n1", AgentID: "a1", Level: LevelRead, ExpiresAt: time.Now().Add(time.Hour)}
	if err := c.SignDual(priv, pqsign.AlgMLDSA65, seed); err != nil {
		t.Fatal(err)
	}
	if c.PQ == nil {
		t.Fatal("双签后应有 PQ 证明")
	}
	if err := c.VerifyWithPolicy(true); err != nil {
		t.Fatalf("严格模式应通过: %v", err)
	}
}

func TestLegacyCardStillVerifiesButFailsStrict(t *testing.T) {
	_, priv, _ := testKeyPair(t)
	c := &Card{NodeID: "n1", AgentID: "a1", Level: LevelRead, ExpiresAt: time.Now().Add(time.Hour)}
	if err := c.Sign(priv); err != nil {
		t.Fatal(err)
	}
	if err := c.VerifyWithPolicy(false); err != nil {
		t.Fatalf("兼容模式应接受旧卡: %v", err)
	}
	if err := c.VerifyWithPolicy(true); err == nil {
		t.Fatal("严格模式应拒绝没有 PQ 的旧卡")
	}
}

func TestCardTamperedPQFails(t *testing.T) {
	_, priv, seed := testKeyPair(t)
	c := &Card{NodeID: "n1", AgentID: "a1", Level: LevelRead, ExpiresAt: time.Now().Add(time.Hour)}
	if err := c.SignDual(priv, pqsign.AlgMLDSA65, seed); err != nil {
		t.Fatal(err)
	}
	c.PQ.Sig[0] ^= 0xff
	if err := c.Verify(); err == nil {
		t.Fatal("被改的 PQ 签名必须失败")
	} else if !strings.Contains(err.Error(), "后量子") {
		t.Fatalf("错误应指向 PQ 证明: %v", err)
	}
}

func TestHubRequirePQRejectsLegacyCard(t *testing.T) {
	_, priv, _ := testKeyPair(t)
	h := NewHub()
	h.RequirePQ = true
	c := &Card{NodeID: "n1", AgentID: "a1", Level: LevelRead, ExpiresAt: time.Now().Add(time.Hour)}
	if err := c.Sign(priv); err != nil {
		t.Fatal(err)
	}
	if err := h.Register(c); err == nil {
		t.Fatal("RequirePQ 下旧卡不应登记成功")
	}
}

func TestEnvelopeDualVerifies(t *testing.T) {
	_, priv, seed := testKeyPair(t)
	c := &Card{NodeID: "n1", AgentID: "a1", Level: LevelRead, ExpiresAt: time.Now().Add(time.Hour)}
	if err := c.SignDual(priv, pqsign.AlgMLDSA65, seed); err != nil {
		t.Fatal(err)
	}
	e := &Envelope{
		ID: "t1", FromNode: "n1", FromAgent: "a1", ToNode: "n2",
		Level: LevelRead, Deadline: time.Now().Add(time.Minute), Nonce: "nonce-1",
	}
	if err := SignEnvelopeDual(priv, pqsign.AlgMLDSA65, seed, e); err != nil {
		t.Fatal(err)
	}
	if err := VerifyEnvelopeWithPolicy(c, e, nil, true); err != nil {
		t.Fatalf("双签信封应通过: %v", err)
	}
}

func TestEnvelopeLegacyUnderStrictFails(t *testing.T) {
	_, priv, _ := testKeyPair(t)
	c := &Card{NodeID: "n1", AgentID: "a1", Level: LevelRead, ExpiresAt: time.Now().Add(time.Hour)}
	if err := c.Sign(priv); err != nil {
		t.Fatal(err)
	}
	e := &Envelope{
		ID: "t1", FromNode: "n1", FromAgent: "a1", ToNode: "n2",
		Level: LevelRead, Deadline: time.Now().Add(time.Minute), Nonce: "nonce-1",
	}
	if err := SignEnvelope(priv, e); err != nil {
		t.Fatal(err)
	}
	if err := VerifyEnvelopeWithPolicy(c, e, nil, false); err != nil {
		t.Fatalf("兼容模式应接受旧信封: %v", err)
	}
	if err := VerifyEnvelopeWithPolicy(c, e, nil, true); err == nil {
		t.Fatal("严格模式应拒绝旧信封")
	}
}
