// Package keyfile 定义 TSG 的密钥文件容器 v2。
//
// 为什么要有容器：v5.5.84 之前，state 下的密钥是"裸字节"——审计钥 32 字节、
// mesh 私钥 64 字节，靠文件长度区分。裸格式有两个问题：
//  1. 没法标算法。以后同一目录要同时放 Ed25519 与 ML-DSA 密钥时，长度不再唯一；
//  2. 没法带元信息。密钥 id、生成时间、版本都得靠猜，轮换与归档没有依据。
//
// 容器格式固定 28 字节头 + 载荷 + 8 字节校验：
//
//	0    6   magic "TSGKEY"
//	6    1   version（当前 1）
//	7    1   alg id（见 Alg）
//	8    8   key id = sha256(payload) 前 8 字节
//	16   8   created（Unix 秒，大端）
//	24   4   payload 长度（大端）
//	28   N   payload
//	28+N 8   checksum = sha256(前面所有字节) 前 8 字节
//
// 兼容策略：加载端先试容器；magic 不匹配时回退裸格式（由调用方按长度判断）。
// 但 magic 匹配而校验失败时**绝不回退**——那只可能是损坏或截断的容器，
// 当成裸钥读会把损坏文件误认成一把新钥匙。
package keyfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

const (
	// Magic 是容器文件头。裸密钥几乎不可能以这 6 个字节开头，误判概率可忽略。
	Magic = "TSGKEY"
	// Version 是当前容器版本。
	Version = 1

	headerSize   = 28
	checksumSize = 8

	// MaxPayload 防止损坏的长度字段导致巨量分配。
	MaxPayload = 1 << 20
)

// ErrNotContainer 表示这段字节不是容器（magic 不匹配），调用方可以安全回退裸格式。
var ErrNotContainer = errors.New("not a TSG key container")

// Alg 是密钥算法编号。编号写进文件，加载端据此判断"这把钥能不能用于当前用途"。
type Alg uint8

const (
	AlgRaw        Alg = 0 // 未标注（容器不应使用，保留给未来）
	AlgHMACSHA256 Alg = 1
	AlgEd25519    Alg = 2
	AlgMLDSA44    Alg = 3
	AlgMLDSA65    Alg = 4
	AlgMLDSA87    Alg = 5
)

// String 返回稳定的算法名（用于日志与诊断，不写进文件）。
func (a Alg) String() string {
	switch a {
	case AlgRaw:
		return "raw"
	case AlgHMACSHA256:
		return "hmac-sha256"
	case AlgEd25519:
		return "ed25519"
	case AlgMLDSA44:
		return "mldsa44"
	case AlgMLDSA65:
		return "mldsa65"
	case AlgMLDSA87:
		return "mldsa87"
	default:
		return fmt.Sprintf("alg-%d", uint8(a))
	}
}

// Container 是解码后的容器内容。
type Container struct {
	Alg     Alg
	KeyID   [8]byte
	Created time.Time
	Payload []byte
}

// Encode 生成容器字节。created 为零值时写当前时间。
func Encode(alg Alg, payload []byte, created time.Time) []byte {
	if created.IsZero() {
		created = time.Now()
	}
	sum := sha256.Sum256(payload)
	buf := make([]byte, headerSize+len(payload)+checksumSize)
	copy(buf[0:6], Magic)
	buf[6] = Version
	buf[7] = byte(alg)
	copy(buf[8:16], sum[:8])
	binary.BigEndian.PutUint64(buf[16:24], uint64(created.Unix()))
	binary.BigEndian.PutUint32(buf[24:28], uint32(len(payload)))
	copy(buf[headerSize:], payload)
	all := sha256.Sum256(buf[:headerSize+len(payload)])
	copy(buf[headerSize+len(payload):], all[:checksumSize])
	return buf
}

// Decode 解析容器。magic 不匹配返回 ErrNotContainer；其余错误都表示"这是坏容器"。
func Decode(raw []byte) (*Container, error) {
	if len(raw) < len(Magic) || string(raw[:len(Magic)]) != Magic {
		return nil, ErrNotContainer
	}
	if len(raw) < headerSize+checksumSize {
		return nil, errors.New(fmt.Sprintf("密钥容器被截断：%d 字节，少于最小长度 %d", len(raw), headerSize+checksumSize))
	}
	if raw[6] != Version {
		return nil, errors.New(fmt.Sprintf("密钥容器版本 %d 不受支持（当前 %d）", raw[6], Version))
	}
	n := int(binary.BigEndian.Uint32(raw[24:28]))
	if n < 0 || n > MaxPayload || len(raw) != headerSize+n+checksumSize {
		return nil, errors.New(fmt.Sprintf("密钥容器长度字段与文件大小不符（payload=%d，文件=%d）", n, len(raw)))
	}
	want := sha256.Sum256(raw[:headerSize+n])
	if !bytes.Equal(want[:checksumSize], raw[headerSize+n:]) {
		return nil, errors.New("密钥容器校验和不符（文件被截断或改动）")
	}
	// v5.5.89：头部 keyid 必须与载荷重算值一致。校验和只能证明"整段字节没坏"，
	// 不能证明"头部写的是这把钥的 id"——不比对的话，一只手工改过头部并重算校验和的
	// 容器仍能解码成功，日志与运维比对看到的 id 与真实密钥对不上。
	sum := sha256.Sum256(raw[headerSize : headerSize+n])
	if !bytes.Equal(raw[8:16], sum[:8]) {
		return nil, errors.New("密钥容器头部 keyid 与载荷不符")
	}
	var c Container
	c.Alg = Alg(raw[7])
	copy(c.KeyID[:], sum[:8])
	c.Created = time.Unix(int64(binary.BigEndian.Uint64(raw[16:24])), 0).UTC()
	c.Payload = append([]byte(nil), raw[headerSize:headerSize+n]...)
	return &c, nil
}

// KeyIDHex 返回 16 位十六进制 key id，便于日志与运维比对。
func (c *Container) KeyIDHex() string {
	return fmt.Sprintf("%x", c.KeyID[:])
}
