package keyfile

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte{0x5a}, 32)
	created := time.Unix(1700000000, 0).UTC()
	b := Encode(AlgHMACSHA256, payload, created)
	c, err := Decode(b)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if c.Alg != AlgHMACSHA256 {
		t.Fatalf("alg = %v, want %v", c.Alg, AlgHMACSHA256)
	}
	if !bytes.Equal(c.Payload, payload) {
		t.Fatal("payload 不一致")
	}
	if !c.Created.Equal(created) {
		t.Fatalf("created = %v, want %v", c.Created, created)
	}
	sum := sha256.Sum256(payload)
	if !bytes.Equal(c.KeyID[:], sum[:8]) {
		t.Fatal("key id 不是 payload 的 sha256 前 8 字节")
	}
	if got := c.KeyIDHex(); len(got) != 16 {
		t.Fatalf("KeyIDHex 长度 = %d, want 16", len(got))
	}
}

func TestNotContainer(t *testing.T) {
	for _, raw := range [][]byte{
		nil,
		{0x01, 0x02, 0x03},
		bytes.Repeat([]byte{0x11}, 32),
		[]byte("TSGKE"), // 少一个字节
	} {
		if _, err := Decode(raw); !errors.Is(err, ErrNotContainer) {
			t.Fatalf("Decode(%d 字节) err = %v, want ErrNotContainer", len(raw), err)
		}
	}
}

func TestCorruptContainerDoesNotFallBack(t *testing.T) {
	payload := bytes.Repeat([]byte{0x01}, 32)
	b := Encode(AlgEd25519, payload, time.Time{})
	// 截断：magic 还在，但不够一个完整容器。
	short := b[:headerSize+2]
	if _, err := Decode(short); errors.Is(err, ErrNotContainer) || err == nil {
		t.Fatalf("截断容器应返回坏容器错误，实际 %v", err)
	}
	// 改一个载荷字节，校验和必须失败。
	b[headerSize] ^= 0xff
	if _, err := Decode(b); err == nil {
		t.Fatal("改动的容器不应解码成功")
	}
}

func TestLengthMismatch(t *testing.T) {
	b := Encode(AlgHMACSHA256, bytes.Repeat([]byte{0x02}, 32), time.Time{})
	b = append(b, 0x00) // 尾部多余字节
	if _, err := Decode(b); err == nil {
		t.Fatal("尾部多字节不应解码成功")
	}
}

func TestContainerVersionRejected(t *testing.T) {
	b := Encode(AlgHMACSHA256, []byte{1, 2, 3}, time.Time{})
	b[6] = 9
	if _, err := Decode(b); err == nil {
		t.Fatal("未知版本不应解码成功")
	}
}

// v5.5.89：校验和只能证明字节完整，不能证明头部 keyid 属于这段载荷。
// 改 keyid 后重算校验和，旧实现会静默接受，头部 id 与真实密钥从此对不上。
func TestHeaderKeyIDMismatchRejected(t *testing.T) {
	payload := bytes.Repeat([]byte{0x33}, 32)
	b := Encode(AlgHMACSHA256, payload, time.Time{})
	n := len(payload)
	b[8] ^= 0xff // 只改头部 keyid，不改载荷
	sum := sha256.Sum256(b[:headerSize+n])
	copy(b[headerSize+n:], sum[:8]) // 重算校验和，让"整段没坏"这一关通过

	if _, err := Decode(b); err == nil {
		t.Fatal("头部 keyid 与载荷不符的容器不应解码成功")
	}
}
