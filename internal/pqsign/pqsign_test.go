package pqsign

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
)

func edKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestRoundTripAllParams(t *testing.T) {
	for _, alg := range []string{AlgMLDSA44, AlgMLDSA65, AlgMLDSA87} {
		t.Run(alg, func(t *testing.T) {
			edPub, edPriv := edKey(t)
			seed, pub, err := GenerateKey(alg)
			if err != nil {
				t.Fatal(err)
			}
			msg := []byte("tsg test message")
			p, err := Sign(alg, seed, edPriv, msg)
			if err != nil {
				t.Fatal(err)
			}
			if string(p.Pub) != string(pub) {
				t.Fatal("Sign 生成的公钥与 GenerateKey 不一致")
			}
			if err := Verify(p, edPub, msg); err != nil {
				t.Fatalf("Verify: %v", err)
			}
		})
	}
}

func TestWrongMessageFails(t *testing.T) {
	edPub, edPriv := edKey(t)
	seed, _, _ := GenerateKey(AlgMLDSA65)
	p, err := Sign(AlgMLDSA65, seed, edPriv, []byte("original"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(p, edPub, []byte("tampered")); err == nil {
		t.Fatal("改过的消息不应验过")
	}
}

func TestSwapPQKeyFailsBind(t *testing.T) {
	edPub, edPriv := edKey(t)
	seedA, _, _ := GenerateKey(AlgMLDSA65)
	seedB, _, _ := GenerateKey(AlgMLDSA65)
	pA, _ := Sign(AlgMLDSA65, seedA, edPriv, []byte("m"))
	pB, _ := Sign(AlgMLDSA65, seedB, edPriv, []byte("m"))
	// 把 A 的公钥换成 B 的公钥，但保留 A 的绑定：绑定必须失败。
	pA.Pub = pB.Pub
	if err := Verify(pA, edPub, []byte("m")); err == nil {
		t.Fatal("换公钥应触发绑定失败")
	}
}

func TestBindToOtherIdentityFails(t *testing.T) {
	_, edPrivA := edKey(t)
	edPubB, _ := edKey(t)
	_, pub, _ := GenerateKey(AlgMLDSA65)
	bind, err := Bind(edPrivA, pub)
	if err != nil {
		t.Fatal(err)
	}
	p := &Proof{Alg: AlgMLDSA65, Pub: pub, Bind: bind, Sig: make([]byte, 3309)}
	// 用 B 的公钥验 A 的绑定，必须失败（先卡在绑定这一步，不进入签名长度检查）。
	if err := Verify(p, edPubB, []byte("m")); err == nil {
		t.Fatal("别人的身份不应验过绑定")
	}
}

func TestUnsupportedAlg(t *testing.T) {
	if Supported("mldsa99") {
		t.Fatal("未支持的算法不应报告可用")
	}
	if _, _, err := GenerateKey("mldsa99"); !errors.Is(err, ErrUnsupportedAlg) {
		t.Fatalf("GenerateKey err = %v", err)
	}
}

func TestNoProofPolicy(t *testing.T) {
	edPub, _ := edKey(t)
	if err := VerifyWithPolicy(nil, edPub, []byte("m"), false); err != nil {
		t.Fatalf("非严格模式应放行 nil 证明: %v", err)
	}
	if err := VerifyWithPolicy(nil, edPub, []byte("m"), true); !errors.Is(err, ErrNoProof) {
		t.Fatalf("严格模式应拒绝 nil 证明: %v", err)
	}
}

func TestProofJSONRoundTrip(t *testing.T) {
	edPub, edPriv := edKey(t)
	seed, _, _ := GenerateKey(AlgMLDSA65)
	p, _ := Sign(AlgMLDSA65, seed, edPriv, []byte("m"))
	b, err := Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	q, err := Unmarshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(q, edPub, []byte("m")); err != nil {
		t.Fatal(err)
	}
}
