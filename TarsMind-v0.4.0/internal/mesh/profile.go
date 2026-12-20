package mesh

// profile.go —— v5.5.89 组网里的“人”的标签。
//
// 能力卡回答“这台机器能做什么”，Profile 回答“这个人是谁、在团队里是什么角色”。
// 两者分开签名：Profile 用同一把 Ed25519 私钥签，但不改 Card 的 canonical 字节，
// 旧节点仍能验旧卡；新节点把 Profile 随发现包一起广播，只用于展示和通知准入提示。
//
// 注意：Role 是“自称的组织角色”，不是权限凭证。真正的准入仍由访问密钥 + 公钥指纹
// 信任决定；消息接收方可以要求发送者必须是自己钉住的老板指纹。

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	RoleOwner  = "owner"  // 老板：可发团队通知
	RoleAdmin  = "admin"  // 管理员：可发团队通知
	RoleMember = "member" // 员工：只接收
)

// NormalizeRole 只接受三个稳定值；空值按员工处理（最小权限）。
func NormalizeRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case RoleOwner:
		return RoleOwner
	case RoleAdmin:
		return RoleAdmin
	case RoleMember:
		return RoleMember
	default:
		return RoleMember
	}
}

func roleCanNotify(role string) bool {
	r := NormalizeRole(role)
	return r == RoleOwner || r == RoleAdmin
}

// Profile 是一个节点的团队身份标签，随发现信标广播。
type Profile struct {
	NodeID    string `json:"nodeId"`
	AgentID   string `json:"agentId"`
	Nickname  string `json:"nickname"`
	Role      string `json:"role"`
	UpdatedAt int64  `json:"updatedAt"`
	Sig       []byte `json:"sig"`
}

func (p *Profile) canonical() ([]byte, error) {
	cp := *p
	cp.Sig = nil
	return json.Marshal(&cp)
}

// Sign 用节点的 Ed25519 私钥给 Profile 签名。
func (p *Profile) Sign(priv ed25519.PrivateKey) error {
	if p == nil {
		return errors.New("profile 为空")
	}
	if len(priv) != ed25519.PrivateKeySize {
		return errors.New("profile 私钥长度非法")
	}
	if p.UpdatedAt == 0 {
		p.UpdatedAt = time.Now().Unix()
	}
	b, err := p.canonical()
	if err != nil {
		return err
	}
	p.Sig = ed25519.Sign(priv, b)
	return nil
}

// VerifyProfile 用能力卡公钥校验 Profile；不校验节点身份绑定，调用方需先比对 NodeID/AgentID。
func VerifyProfile(pub ed25519.PublicKey, p *Profile) error {
	if p == nil {
		return errors.New("profile 为空")
	}
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("profile 公钥长度非法")
	}
	if len(p.Sig) != ed25519.SignatureSize {
		return errors.New("profile 签名长度非法")
	}
	if p.Nickname == "" || len([]rune(p.Nickname)) > 32 {
		return errors.New("昵称长度非法")
	}
	if !roleCanNotify(p.Role) && NormalizeRole(p.Role) != RoleMember {
		return errors.New("角色非法")
	}
	b, err := p.canonical()
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, b, p.Sig) {
		return errors.New("profile 签名不匹配")
	}
	return nil
}

// ProfileFingerprint 给“老板指纹”比对用，返回与 Card 同口径的 16 位指纹。
func ProfileFingerprint(pub []byte) string {
	if len(pub) == 0 {
		return ""
	}
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

func profileSummary(p *Profile) string {
	if p == nil {
		return "未设置"
	}
	return fmt.Sprintf("%s（%s）", p.Nickname, p.Role)
}
