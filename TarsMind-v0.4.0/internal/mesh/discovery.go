package mesh

// discovery.go —— 局域网自动发现（v5.5.89）
//
// 设计取舍：不引入 mDNS/SSDP 第三方库，也不额外监听 HTTP 端口。用一条
// 受签名保护的 UDP 广播作为"我在线、这是我"的信标：
//   - 信标里带完整能力卡（Ed25519 自签名，requirePQ 时还要带 ML-DSA 证明）；
//   - 收到后只登记到"发现列表"，不会自动授予任务执行权；
//   - 用户点一次"信任并连接"后，按公钥指纹钉扎，后续重启自动恢复。
//
// 这不是"内网就信"：没有点信任的设备只能出现在列表里，不能进 Hub。
// 发现包限制在 16KB，避免被大载荷拖住；真正的身份仍以 /api/mesh/card 为准。

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"
)

const (
	// DiscoveryPort 局域网发现端口。默认固定，避免每个节点各配一个端口互相看不见。
	DiscoveryPort = 18891
	// DiscoveryMagic 协议标记，防止误收其他 UDP 服务的包。
	DiscoveryMagic = "TSG-DISCOVER/1"
	// TeamMessageMagic 团队通知包标记。复用发现 socket，避免再开一个对局域网
	// 暴露的 HTTP 端口；消息本体仍然由发送方签名，接收方按已信任卡验签。
	TeamMessageMagic = "TSG-TEAM/1"
	// TaskMagic 派工单标记。与团队通知共用发现 socket，但走独立标记，
	// 避免“聊天消息”和“要回执的工单”混在一条通道里互相误判。
	TaskMagic = "TSG-TASK/1"
	// DiscoveryInterval 自动广播间隔。
	DiscoveryInterval = 10 * time.Second
	// DiscoveryTTL 超过这个时间没收到信标就视为离线。
	DiscoveryTTL = 35 * time.Second
	// discoveryMaxPacket 发现包上限。完整双签卡约 8KB，留余量但不允许任意大包。
	discoveryMaxPacket = 16 << 10
)

// DiscoveryOptions 创建一个发现器所需的最小参数。
type DiscoveryOptions struct {
	Port      int                    // 0 = 由系统分配，仅测试使用
	Interval  time.Duration          // 0 = DiscoveryInterval
	TTL       time.Duration          // 0 = DiscoveryTTL
	Self      *Card                  // 本机能力卡（必须已签名）
	Profile   *Profile               // 可选的团队身份标签（与 Card 同一把私钥签名）
	RequirePQ bool                   // true = 信标里的卡必须带可验证 ML-DSA 证明
	Auto      bool                   // true = 启动后周期广播；false 只监听、由 Scan 手动触发
	OnPeer    func(Peer)             // 可选：收到可信新信标后的回调（不得阻塞）
	OnMessage func([]byte, net.Addr) // 可选：收到团队通知原始 JSON 后的回调（不得阻塞）
	OnTask    func([]byte, net.Addr) // 可选：收到派工单原始 JSON 后的回调（不得阻塞）
}

// Peer 一台被发现的设备。Trusted 只是"指纹在信任列表里"，
// 是否已登记进 Hub 由上层决定，避免发现层拥有准入权。
type Peer struct {
	Card         Card      `json:"card"`
	Addr         string    `json:"addr"`
	Fingerprint  string    `json:"fingerprint"`
	LastSeen     time.Time `json:"lastSeen"`
	Trusted      bool      `json:"trusted"`
	Nickname     string    `json:"nickname,omitempty"`
	Role         string    `json:"role,omitempty"`
	ProfileValid bool      `json:"profileValid"`
}

// Discoverer 局域网发现器。一个进程只应创建一个；测试可创建多个并使用端口 0。
type Discoverer struct {
	conn      *net.UDPConn
	port      int
	interval  time.Duration
	ttl       time.Duration
	self      Card
	selfFP    string
	profile   *Profile
	profileMu sync.Mutex
	requirePQ bool
	auto      bool
	onPeer    func(Peer)
	onMessage func([]byte, net.Addr)
	onTask    func([]byte, net.Addr)

	mu      sync.Mutex
	peers   map[string]Peer
	trusted map[string]bool
	closed  bool
	now     func() time.Time
}

// NewDiscoverer 绑定 UDP 端口并准备发现。Self 必须是一张已经自签名的能力卡。
func NewDiscoverer(opts DiscoveryOptions) (*Discoverer, error) {
	if opts.Self == nil {
		return nil, errors.New("发现器缺少本机能力卡")
	}
	if err := opts.Self.VerifyWithPolicy(opts.RequirePQ); err != nil {
		return nil, fmt.Errorf("本机能力卡无效：%w", err)
	}
	if opts.Interval <= 0 {
		opts.Interval = DiscoveryInterval
	}
	if opts.TTL <= 0 {
		opts.TTL = DiscoveryTTL
	}
	port := opts.Port
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("发现端口非法：%d", port)
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	if err != nil {
		return nil, fmt.Errorf("监听 UDP %d 失败：%w", port, err)
	}
	local := conn.LocalAddr().(*net.UDPAddr)
	self := cloneCard(*opts.Self)
	var prof *Profile
	if opts.Profile != nil {
		cp := *opts.Profile
		cp.Sig = append([]byte(nil), opts.Profile.Sig...)
		prof = &cp
	}
	return &Discoverer{
		conn:      conn,
		port:      local.Port,
		interval:  opts.Interval,
		ttl:       opts.TTL,
		self:      self,
		selfFP:    self.Fingerprint(),
		profile:   prof,
		requirePQ: opts.RequirePQ,
		auto:      opts.Auto,
		onPeer:    opts.OnPeer,
		onMessage: opts.OnMessage,
		onTask:    opts.OnTask,
		peers:     make(map[string]Peer),
		trusted:   make(map[string]bool),
		now:       time.Now,
	}, nil
}

// Addr 返回实际监听地址（端口 0 时是系统分配的端口）。
func (d *Discoverer) Addr() string {
	if d == nil || d.conn == nil {
		return ""
	}
	return d.conn.LocalAddr().String()
}

// Close 关闭 socket；可重复调用。
func (d *Discoverer) Close() error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	d.mu.Unlock()
	return d.conn.Close()
}

// SetProfile 更新本机广播的团队身份标签；传 nil 表示撤回。
func (d *Discoverer) SetProfile(p *Profile) {
	if d == nil {
		return
	}
	d.profileMu.Lock()
	if p == nil {
		d.profile = nil
	} else {
		cp := *p
		cp.Sig = append([]byte(nil), p.Sig...)
		d.profile = &cp
	}
	d.profileMu.Unlock()
}

// SetTrusted 更新信任指纹集合。已在列表里的 Peer 会立即反映新的 Trusted 状态。
func (d *Discoverer) SetTrusted(fingerprints []string) {
	if d == nil {
		return
	}
	set := make(map[string]bool, len(fingerprints))
	for _, fp := range fingerprints {
		fp = normalizeFingerprint(fp)
		if fp != "" {
			set[fp] = true
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.trusted = set
	for fp, p := range d.peers {
		p.Trusted = set[fp]
		d.peers[fp] = p
	}
}

// Peers 返回当前发现列表（按最近看到排序，不含本机）。
func (d *Discoverer) Peers() []Peer {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.clock()
	out := make([]Peer, 0, len(d.peers))
	for fp, p := range d.peers {
		if now.Sub(p.LastSeen) > d.ttl {
			delete(d.peers, fp)
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].Fingerprint < out[j].Fingerprint
		}
		return out[i].LastSeen.After(out[j].LastSeen)
	})
	return out
}

// Run 接收信标并周期广播，直到 ctx 取消。调用前应已通过 NewDiscoverer 绑定端口。
func (d *Discoverer) Run(ctx context.Context) {
	if d == nil {
		return
	}
	defer d.Close()
	if d.auto {
		d.Announce()
	}
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	buf := make([]byte, discoveryMaxPacket)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if d.auto {
				d.Announce()
			}
		default:
		}
		// 1 秒读超时让 ctx 取消能及时生效；超时后继续下一轮。
		_ = d.conn.SetReadDeadline(time.Now().Add(time.Second))
		n, addr, err := d.conn.ReadFromUDP(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			// socket 已关闭或出现不可恢复错误：退出，交给 worker 重启。
			return
		}
		_ = d.Observe(buf[:n], addr)
	}
}

// SendTeam 通过发现 socket 向指定对端发送一条团队通知原始 JSON。
func (d *Discoverer) SendTeam(addr string, payload []byte) error {
	return d.sendWire(TeamMessageMagic, addr, payload)
}

// SendTask 通过发现 socket 向指定对端发送一张派工单原始 JSON。
// 与 SendTeam 共用同一条 UDP 通道和同一套地址白名单，不额外暴露端口。
func (d *Discoverer) SendTask(addr string, payload []byte) error {
	return d.sendWire(TaskMagic, addr, payload)
}

// sendWire 把 payload 套上协议标记后发往一个局域网地址。
// 只允许发往 IPv4 私网/回环/链路本地地址，避免把组网通道当公网代理。
func (d *Discoverer) sendWire(magic, addr string, payload []byte) error {
	if d == nil || d.conn == nil {
		return errors.New("发现器未启动")
	}
	if len(payload) == 0 || len(payload) > discoveryMaxPacket-64 {
		return errors.New("消息超出 UDP 通道上限")
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("对端地址非法：%w", err)
	}
	portNum, err := strconv.Atoi(portText)
	if err != nil || portNum < 1 || portNum > 65535 {
		return errors.New("对端端口非法")
	}
	ip := net.ParseIP(host)
	if ip == nil || !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return errors.New("只发往局域网地址")
	}
	target := &net.UDPAddr{IP: ip, Port: portNum}
	b, err := json.Marshal(teamWire{Magic: magic, Message: payload})
	if err != nil {
		return err
	}
	_, err = d.conn.WriteToUDP(b, target)
	return err
}

// Scan 立即广播一次。它不改变自动广播开关；关闭自动广播时仍可手动搜索。
func (d *Discoverer) Scan() {
	if d != nil {
		d.Announce()
	}
}

type teamWire struct {
	Magic   string          `json:"magic"`
	Message json.RawMessage `json:"message"`
}

type discoveryPacket struct {
	Magic   string   `json:"magic"`
	Card    Card     `json:"card"`
	Profile *Profile `json:"profile,omitempty"`
	SentAt  int64    `json:"sentAt"`
}

// Announce 向默认广播地址和每个 IPv4 网卡的子网广播地址各发一份。
// 不向公网接口做任何事；这里只发 UDP，不带任何认证信息以外的数据。
func (d *Discoverer) Announce() {
	if d == nil || d.conn == nil {
		return
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	d.profileMu.Lock()
	prof := d.profile
	d.profileMu.Unlock()
	pkt, err := json.Marshal(discoveryPacket{
		Magic:   DiscoveryMagic,
		Card:    d.self,
		Profile: prof,
		SentAt:  d.clock().Unix(),
	})
	if err != nil || len(pkt) > discoveryMaxPacket {
		return
	}
	for _, target := range broadcastTargets(d.port) {
		_, _ = d.conn.WriteToUDP(pkt, target)
	}
}

// Observe 处理一个收到的发现包。导出是为了单元测试能直接喂包，
// 生产路径由 Run 调用；它不依赖 socket 状态。
func (d *Discoverer) Observe(packet []byte, from net.Addr) error {
	if d == nil {
		return errors.New("发现器为空")
	}
	if len(packet) == 0 || len(packet) > discoveryMaxPacket {
		return errors.New("发现包大小非法")
	}
	var probe struct {
		Magic string `json:"magic"`
	}
	if err := json.Unmarshal(packet, &probe); err != nil {
		return fmt.Errorf("发现包不是合法 JSON：%w", err)
	}
	if probe.Magic == TaskMagic {
		var tw teamWire
		if err := json.Unmarshal(packet, &tw); err != nil || len(tw.Message) == 0 {
			return errors.New("派工单包非法")
		}
		if d.onTask != nil {
			d.onTask(tw.Message, from)
		}
		return nil
	}
	if probe.Magic == TeamMessageMagic {
		var tw teamWire
		if err := json.Unmarshal(packet, &tw); err != nil || len(tw.Message) == 0 {
			return errors.New("团队消息包非法")
		}
		if d.onMessage != nil {
			d.onMessage(tw.Message, from)
		}
		return nil
	}
	if probe.Magic != DiscoveryMagic {
		return errors.New("发现包协议标记不匹配")
	}
	var p discoveryPacket
	if err := json.Unmarshal(packet, &p); err != nil {
		return fmt.Errorf("发现包不是合法 JSON：%w", err)
	}
	if p.Card.NodeID == "" {
		return errors.New("发现包缺少节点身份")
	}
	if err := p.Card.VerifyWithPolicy(d.requirePQ); err != nil {
		return fmt.Errorf("发现包能力卡无效：%w", err)
	}
	now := d.clock()
	if p.Card.Expired(now) {
		return errors.New("发现包能力卡已过期")
	}
	fp := p.Card.Fingerprint()
	if fp == d.selfFP {
		return nil
	}
	addr := ""
	if from != nil {
		addr = from.String()
	}
	nickname, role, profileValid := "", "", false
	if p.Profile != nil {
		// Profile 必须与能力卡同一身份、同一把公钥签，且字段不能越界。
		if p.Profile.NodeID == p.Card.NodeID && p.Profile.AgentID == p.Card.AgentID {
			if err := VerifyProfile(ed25519.PublicKey(p.Card.PubKey), p.Profile); err == nil {
				nickname = p.Profile.Nickname
				role = NormalizeRole(p.Profile.Role)
				profileValid = true
			}
		}
	}
	d.mu.Lock()
	trusted := d.trusted[fp]
	p.Card = cloneCard(p.Card)
	d.peers[fp] = Peer{
		Card:         p.Card,
		Addr:         addr,
		Fingerprint:  fp,
		LastSeen:     now,
		Trusted:      trusted,
		Nickname:     nickname,
		Role:         role,
		ProfileValid: profileValid,
	}
	d.mu.Unlock()
	if trusted && d.onPeer != nil {
		// 回调只做登记，不执行任务；放到锁外，避免上层回调再取锁。
		d.onPeer(Peer{Card: p.Card, Addr: addr, Fingerprint: fp, LastSeen: now, Trusted: true, Nickname: nickname, Role: role, ProfileValid: profileValid})
	}
	return nil
}

func (d *Discoverer) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

func (d *Discoverer) portOrDefault() int {
	if d.port > 0 {
		return d.port
	}
	return DiscoveryPort
}

func broadcastTargets(port int) []*net.UDPAddr {
	if port <= 0 {
		port = DiscoveryPort
	}
	targets := []*net.UDPAddr{{IP: net.IPv4bcast, Port: port}}
	ifaces, err := net.Interfaces()
	if err != nil {
		return targets
	}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil || len(ipnet.Mask) != 4 {
				continue
			}
			b := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				b[i] = ip4[i] | ^ipnet.Mask[i]
			}
			if b.Equal(ip4) {
				continue
			}
			targets = append(targets, &net.UDPAddr{IP: b, Port: port})
		}
	}
	return targets
}

func cloneCard(c Card) Card {
	cp := c
	cp.Caps = append([]string(nil), c.Caps...)
	cp.PubKey = append([]byte(nil), c.PubKey...)
	cp.Sig = append([]byte(nil), c.Sig...)
	if c.PQ != nil {
		pq := *c.PQ
		pq.Pub = append([]byte(nil), c.PQ.Pub...)
		pq.Bind = append([]byte(nil), c.PQ.Bind...)
		pq.Sig = append([]byte(nil), c.PQ.Sig...)
		cp.PQ = &pq
	}
	return cp
}

func normalizeFingerprint(fp string) string {
	out := make([]byte, 0, len(fp))
	for _, r := range fp {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			out = append(out, byte(r))
		}
	}
	return string(out)
}
