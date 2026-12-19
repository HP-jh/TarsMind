// Package pqsign 提供"Ed25519 身份 + ML-DSA 附加签名"的双签信封。
//
// 设计目标是**不改变既有 Ed25519 口径**：旧验签方看到的仍是原来的字节与原来的
// Ed25519 签名，新验签方多验一份 ML-DSA 证明。为此信封里带三样东西：
//
//	Alg   ML-DSA 参数集（mldsa44 / mldsa65 / mldsa87）
//	Pub   ML-DSA 公钥
//	Bind  Ed25519 身份钥对 "这段 ML-DSA 公钥属于这个身份" 的绑定签名
//	Sig   ML-DSA 对消息本体的签名
//
// 没有 Bind 的裸公钥是可替换的：攻击者可以换掉 Pub 并用自己持有的 ML-DSA 私钥
// 重签消息。Bind 把 Pub 钉在 Ed25519 身份上，换 Pub 就验不过。
//
// 绑定消息带域分隔与两把公钥的摘要，避免跨协议复用：
//
//	"tsg-pq-bind-v1|" + hex(sha256(edPub)) + "|" + hex(sha256(pqPub))
package pqsign

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	AlgMLDSA44 = "mldsa44"
	AlgMLDSA65 = "mldsa65"
	AlgMLDSA87 = "mldsa87"

	bindPrefix = "tsg-pq-bind-v1"
)

// ErrUnsupportedAlg 表示算法名不受支持。调用方应把它当作"配置错误"而不是"签名无效"。
var ErrUnsupportedAlg = errors.New("unsupported ML-DSA algorithm")

// Proof 是附加在旧签名旁边的一份后量子证明。
type Proof struct {
	Alg  string `json:"alg"`
	Pub  []byte `json:"pub"`
	Bind []byte `json:"bind"`
	Sig  []byte `json:"sig"`
}

func paramsFor(alg string) (mldsa.Parameters, error) {
	switch alg {
	case AlgMLDSA44:
		return mldsa.MLDSA44(), nil
	case AlgMLDSA65:
		return mldsa.MLDSA65(), nil
	case AlgMLDSA87:
		return mldsa.MLDSA87(), nil
	default:
		return mldsa.Parameters{}, fmt.Errorf("%w: %q", ErrUnsupportedAlg, alg)
	}
}

// Supported 报告算法名是否可用。
func Supported(alg string) bool {
	_, err := paramsFor(alg)
	return err == nil
}

// GenerateKey 生成 ML-DSA 密钥，返回 32 字节种子与公钥。
func GenerateKey(alg string) (seed, pub []byte, err error) {
	p, err := paramsFor(alg)
	if err != nil {
		return nil, nil, err
	}
	sk, err := mldsa.GenerateKey(p)
	if err != nil {
		return nil, nil, err
	}
	return sk.Bytes(), sk.PublicKey().Bytes(), nil
}

// NewKey 从 32 字节种子恢复私钥。
func NewKey(alg string, seed []byte) (*mldsa.PrivateKey, error) {
	p, err := paramsFor(alg)
	if err != nil {
		return nil, err
	}
	if len(seed) != mldsa.PrivateKeySize {
		return nil, errors.New(fmt.Sprintf("ML-DSA 种子长度 %d，应为 %d", len(seed), mldsa.PrivateKeySize))
	}
	return mldsa.NewPrivateKey(p, seed)
}

// BindMessage 生成绑定签名覆盖的字节。
func BindMessage(edPub, pqPub []byte) []byte {
	eh := sha256.Sum256(edPub)
	ph := sha256.Sum256(pqPub)
	return []byte(bindPrefix + "|" + hex.EncodeToString(eh[:]) + "|" + hex.EncodeToString(ph[:]))
}

// Bind 用 Ed25519 身份钥给"ML-DSA 公钥属于我"作证。
func Bind(edPriv ed25519.PrivateKey, pqPub []byte) ([]byte, error) {
	if len(edPriv) != ed25519.PrivateKeySize {
		return nil, errors.New("Ed25519 私钥长度非法")
	}
	pub := edPriv.Public().(ed25519.PublicKey)
	return ed25519.Sign(edPriv, BindMessage(pub, pqPub)), nil
}

// Sign 生成一份双签证明。msg 是旧签名实际覆盖的那段字节（不另造口径）。
func Sign(alg string, seed []byte, edPriv ed25519.PrivateKey, msg []byte) (*Proof, error) {
	sk, err := NewKey(alg, seed)
	if err != nil {
		return nil, err
	}
	pqPub := sk.PublicKey().Bytes()
	bind, err := Bind(edPriv, pqPub)
	if err != nil {
		return nil, err
	}
	sig, err := sk.Sign(nil, msg, nil)
	if err != nil {
		return nil, err
	}
	return &Proof{Alg: alg, Pub: pqPub, Bind: bind, Sig: sig}, nil
}

// Verify 校验一份证明。p 为 nil 表示"没有附加证明"，返回 ErrNoProof，
// 由调用方按策略决定是放行（兼容期）还是拒绝（严格期）。
var ErrNoProof = errors.New("no post-quantum proof attached")

func Verify(p *Proof, edPub ed25519.PublicKey, msg []byte) error {
	if p == nil {
		return ErrNoProof
	}
	if len(edPub) != ed25519.PublicKeySize {
		return errors.New("Ed25519 公钥长度非法")
	}
	params, err := paramsFor(p.Alg)
	if err != nil {
		return err
	}
	if len(p.Pub) != params.PublicKeySize() {
		return errors.New(fmt.Sprintf("ML-DSA 公钥长度 %d，应为 %d", len(p.Pub), params.PublicKeySize()))
	}
	if len(p.Bind) != ed25519.SignatureSize {
		return errors.New(fmt.Sprintf("绑定签名长度 %d，应为 %d", len(p.Bind), ed25519.SignatureSize))
	}
	if !ed25519.Verify(edPub, BindMessage(edPub, p.Pub), p.Bind) {
		return errors.New("ML-DSA 公钥与 Ed25519 身份绑定不匹配")
	}
	if len(p.Sig) != params.SignatureSize() {
		return errors.New(fmt.Sprintf("ML-DSA 签名长度 %d，应为 %d", len(p.Sig), params.SignatureSize()))
	}
	pk, err := mldsa.NewPublicKey(params, p.Pub)
	if err != nil {
		return fmt.Errorf("ML-DSA 公钥非法: %w", err)
	}
	if err := mldsa.Verify(pk, msg, p.Sig, nil); err != nil {
		return fmt.Errorf("ML-DSA 签名不匹配: %w", err)
	}
	return nil
}

// VerifyWithPolicy 按"是否强制后量子"决定 nil 证明的去留。
func VerifyWithPolicy(p *Proof, edPub ed25519.PublicKey, msg []byte, require bool) error {
	if p == nil {
		if require {
			return ErrNoProof
		}
		return nil
	}
	return Verify(p, edPub, msg)
}

// Marshal 把证明序列化成便于落盘的 JSON。
func Marshal(p *Proof) ([]byte, error) {
	if p == nil {
		return nil, ErrNoProof
	}
	return json.Marshal(p)
}

// Unmarshal 解析 JSON 证明。
func Unmarshal(b []byte) (*Proof, error) {
	var p Proof
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("后量子签名文件不是合法 JSON: %w", err)
	}
	if p.Alg == "" {
		return nil, errors.New("后量子签名缺少 alg 字段")
	}
	return &p, nil
}
