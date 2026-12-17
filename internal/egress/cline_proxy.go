package egress

import (
	"context"
	"crypto/rand"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/http/httpproxy"

	"routenest/internal/config"
	"routenest/internal/platform"
	"routenest/internal/transport"
)

// ClineProxyConfig is the persisted Cline egress proxy pool configuration.
type ClineProxyConfig = config.ClineEgress

// DataPathResolver resolves the Cline egress configuration path. The root
// composition replaces this before first use so legacy data-directory probing
// remains part of application startup, while leaf-package users get the
// platform default.
var DataPathResolver = func(name string) string {
	return platform.ResolveDataPath(name, nil)
}

var (
	clineProxyCfg   *ClineProxyConfig
	clineProxyCfgMu sync.Mutex
	clineProxyCount atomic.Uint64
)

func defaultClineProxyConfig() *ClineProxyConfig {
	cfg := config.DefaultClineEgress()
	return &cfg
}

// GetClineProxyConfig 惰性加载配置（避免依赖包初始化顺序）。
func GetClineProxyConfig() *ClineProxyConfig {
	clineProxyCfgMu.Lock()
	defer clineProxyCfgMu.Unlock()
	if clineProxyCfg == nil {
		path := DataPathResolver(config.ClineEgressPath)
		cfg, err := config.LoadClineEgress(path)
		if err != nil {
			platform.BackupCorruptFile(path, err)
		}
		clineProxyCfg = &cfg
	}
	return clineProxyCfg
}

// clineProxyPersistErr 最近一次持久化错误（落盘失败时后台返回 500，避免“保存成功”假象）。
var (
	clineProxyPersistErr   error
	clineProxyPersistErrMu sync.Mutex
)

func setClineProxyPersistErr(err error) {
	clineProxyPersistErrMu.Lock()
	defer clineProxyPersistErrMu.Unlock()
	clineProxyPersistErr = err
}

func GetClineProxyPersistErr() error {
	clineProxyPersistErrMu.Lock()
	defer clineProxyPersistErrMu.Unlock()
	return clineProxyPersistErr
}

// SetClineProxyConfig 原子替换配置并持久化。传输层按请求读取配置，无需重建。
func SetClineProxyConfig(c *ClineProxyConfig) {
	c.Normalize()
	clineProxyCfgMu.Lock()
	clineProxyCfg = c
	clineProxyCfgMu.Unlock()

	if err := config.SaveClineEgress(DataPathResolver(config.ClineEgressPath), c); err != nil {
		log.Printf("cline proxy config save failed: %v", err)
		setClineProxyPersistErr(err)
		return
	}
	setClineProxyPersistErr(nil)
}

func normalizeClineProxyConfig(c *ClineProxyConfig) {
	c.Normalize()
}

// snapshotClineProxyConfig 返回调用时刻的配置快照（深拷贝代理列表）。
// 传输层钩子按「一次请求一次快照」读取，避免同一请求内 active→dial 两次 get
// 之间并发更新导致的判定不一致。
func snapshotClineProxyConfig() (proxies []string, strategy string) {
	cfg := GetClineProxyConfig()
	clineProxyCfgMu.Lock()
	defer clineProxyCfgMu.Unlock()
	return cfg.Snapshot()
}

func clineProxiesActive() bool {
	cfg := GetClineProxyConfig()
	clineProxyCfgMu.Lock()
	defer clineProxyCfgMu.Unlock()
	return len(cfg.Proxies) > 0
}

// pickClineProxy 按策略选代理；未配置返回 "".
func pickClineProxy() string {
	proxies, strategy := snapshotClineProxyConfig()
	return pickFromClineProxies(proxies, strategy)
}

func pickFromClineProxies(proxies []string, strategy string) string {
	n := len(proxies)
	if n == 0 {
		return ""
	}
	idx := int(clineProxyCount.Add(1)-1) % n
	switch strategy {
	case "random":
		idx = randomIntn(n)
	case "fill":
		idx = 0
	}
	return proxies[idx]
}

func randomIntn(n int) int {
	if n <= 0 {
		return 0
	}
	b := make([]byte, 4)
	rand.Read(b)
	v := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	if v < 0 {
		v = -v
	}
	return v % n
}

// clineEnvProxy 环境变量代理回退（可注入接缝，测试用替身）。
//
// 不用 http.ProxyFromEnvironment：它在进程内首次调用时就把环境变量缓存住，
// 此后任何修改（t.Setenv / 运行期改环境）都不再生效——只要先发生过一次出站
// 请求，代理配置就被永久冻结在那一刻（实测导致 TestHTTPTransportUsesHTTPSProxy-
// FromEnvironment 顺序相关地失败）。x/net/http/httpproxy 与标准库同一实现，
// 但每次实时读取环境，语义一致、无进程级缓存。
var clineEnvProxy = func(req *http.Request) (*url.URL, error) {
	return httpproxy.FromEnvironment().ProxyFunc()(req.URL)
}

// clineOutboundProxy 作为全局 transport 的 Proxy 钩子：应用内代理池生效时禁用
// 环境变量代理（隧道在 DialContext 内建立，叠加会双重代理），否则维持原行为。
func clineOutboundProxy(req *http.Request) (*url.URL, error) {
	if clineProxiesActive() {
		return nil, nil
	}
	return clineEnvProxy(req)
}

// clineDialContext 全局 transport 的拨号钩子。应用内代理生效时 addr 一定是目标
// 地址（Proxy 钩子已返回 nil），回环/内网目标直连（自定义 Provider 可能指向本机
// 模型服务），其余经代理池隧道；未生效时直连（可能是环境变量代理地址或目标本身）。
//
// 策略只决定先试哪个代理；拨号失败会依次尝试池中其余代理（见 orderClineProxies），
// 所以「fill」也有故障转移：首个代理不可用时自动改用下一个。
func clineDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if proxies, strategy := snapshotClineProxyConfig(); len(proxies) > 0 && !clineDirectDialHost(addr) {
		if first := pickFromClineProxies(proxies, strategy); first != "" {
			var lastErr error
			for _, p := range orderClineProxies(first, proxies) {
				conn, err := clineProxyDial(ctx, p, network, addr)
				if err == nil {
					markClineProxyUp(p)
					return conn, nil
				}
				if ctx.Err() != nil {
					return nil, err // 调用方已放弃，不是代理的问题
				}
				markClineProxyDown(p)
				lastErr = err
			}
			return nil, lastErr
		}
	}
	d := &net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return d.DialContext(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || clineDirectDialHost(addr) {
		return d.DialContext(ctx, network, addr)
	}
	return d.DialContext(ctx, network, net.JoinHostPort(clineDialHost(ctx, host), port))
}

// clineRescueLogged logs one successful fallback per host so a sinkholed CDN
// does not flood the console on every new connection.
var clineRescueLogged sync.Map

// DialContext exposes the shared sinkhole-aware outbound dialer for transports
// that deliberately bypass the proxy pool but must keep DNS recovery (for
// example a provider egress override set to "direct").
func DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return clineDialContext(ctx, network, addr)
}

// clineDialHost resolves a hostname to a dialable address. Some CDNs (Tencent
// EdgeOne for the WorkBuddy/CodeBuddy domains) publish 0.0.0.1 to clients whose
// region they cannot determine, and WSL NAT64 (64:ff9b::/96) answers are
// unreachable without IPv6; dialing either fails as "connection refused" even
// though the service is up. So: drop unusable addresses, then prefer IPv4
// (NAT64 IPv6 answer first would waste a dial attempt), and when nothing
// usable remains, try the CNAME target and the provider's EdgeOne alias. The
// original hostname is returned when every recovery fails, so ordinary DNS
// failures keep their usual error messages.
func clineDialHost(ctx context.Context, host string) string {
	if ip := net.ParseIP(host); ip != nil {
		return host
	}
	usable, _ := clineUsableAddrs(ctx, host)
	if len(usable) == 0 {
		for _, alias := range clineRescueAliases(ctx, host) {
			rescued, err := clineUsableAddrs(ctx, alias)
			if err != nil || len(rescued) == 0 {
				continue
			}
			usable = rescued
			if _, seen := clineRescueLogged.LoadOrStore(host, true); !seen {
				log.Printf("  dns: %q answered with no routable address; dialing alias %q", host, alias)
			}
			break
		}
	}
	if len(usable) > 0 {
		return usable[0]
	}
	return host
}

// clineRescueAliases lists alternative names to resolve when the requested host
// only returned sinkholed or unreachable answers. The CNAME target is preferred;
// a self-CNAME (which is what the geo-gated EdgeOne answer returns for
// www.workbuddy.ai) is skipped. EdgeOne's documented per-zone alias and, for a
// www host, the apex domain are tried next.
func clineRescueAliases(ctx context.Context, host string) []string {
	base := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if base == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{base: true}
	add := func(name string) {
		name = strings.TrimSuffix(name, ".")
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	if cname, err := net.DefaultResolver.LookupCNAME(ctx, host); err == nil {
		add(strings.ToLower(strings.TrimSuffix(cname, ".")))
	}
	if apex, ok := strings.CutPrefix(base, "www."); ok && apex != "" {
		add(apex)
		add(apex + ".eo.dnse2.com")
	}
	add(base + ".eo.dnse2.com")
	return out
}

func clineUsableAddrs(ctx context.Context, host string) ([]string, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var v4, v6, out []string
	for _, a := range addrs {
		ip := a.IP
		if ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		if ip4 := ip.To4(); ip4 != nil {
			// A "0.0.0.0" or "0.0.0.1" answer is not a routable target: some
			// CDNs (Tencent EdgeOne for workbuddy/codebuddy) publish it when
			// they cannot determine the client region. Dialing it fails as
			// connection refused. Check the 4-byte form: LookupIPAddr may hand
			// back an IPv4-mapped 16-byte address.
			if ip4[0] == 0 && ip4[1] == 0 && ip4[2] == 0 {
				continue
			}
			v4 = append(v4, ip4.String())
			continue
		}
		// Skip 64:ff9b::/96 well-known NAT64 synthesis when no IPv6 route
		// exists; dialing it is a guaranteed refused/unreachable failure.
		if nat64WellKnown(ip) {
			continue
		}
		v6 = append(v6, ip.String())
	}
	out = append(v4, v6...)
	return out, nil
}

func nat64WellKnown(ip net.IP) bool {
	prefix := []byte{0x00, 0x64, 0xff, 0x9b, 0, 0, 0, 0, 0, 0, 0, 0}
	if len(ip) != net.IPv6len {
		return false
	}
	for i, b := range prefix {
		if ip[i] != b {
			return false
		}
	}
	return true
}

// clineProxyFailCooldown 是拨号失败的代理被排到队尾的时长。只是降低优先级，
// 不会把代理排除出池：所有代理都在冷却时仍会按顺序全部再试一遍。
const clineProxyFailCooldown = 30 * time.Second

var (
	clineProxyDial = transport.DialViaProxy // 测试接缝
	clineProxyNow  = time.Now               // 测试接缝

	clineProxyDownMu    sync.Mutex
	clineProxyDownUntil = map[string]time.Time{}
)

func markClineProxyDown(proxy string) {
	clineProxyDownMu.Lock()
	defer clineProxyDownMu.Unlock()
	clineProxyDownUntil[proxy] = clineProxyNow().Add(clineProxyFailCooldown)
}

func markClineProxyUp(proxy string) {
	clineProxyDownMu.Lock()
	defer clineProxyDownMu.Unlock()
	delete(clineProxyDownUntil, proxy)
}

// orderClineProxies 返回本次拨号的尝试顺序：从策略选中的 first 开始沿池循环，
// 近期失败过的代理排在最后；每个地址只出现一次。
func orderClineProxies(first string, proxies []string) []string {
	start := 0
	for i, p := range proxies {
		if p == first {
			start = i
			break
		}
	}
	now := clineProxyNow()
	clineProxyDownMu.Lock()
	defer clineProxyDownMu.Unlock()
	seen := make(map[string]bool, len(proxies))
	var healthy, cooling []string
	for offset := 0; offset < len(proxies); offset++ {
		p := proxies[(start+offset)%len(proxies)]
		if seen[p] {
			continue
		}
		seen[p] = true
		if until, down := clineProxyDownUntil[p]; down && now.Before(until) {
			cooling = append(cooling, p)
		} else {
			healthy = append(healthy, p)
		}
	}
	return append(healthy, cooling...)
}

// clineDirectDialHost 回环 / 内网 / 链路本地目标不走代理（本机 Ollama、LAN 网关等）。
// 仅识别 IP 字面量与 localhost；域名解析到内网地址的场景不处理。
func clineDirectDialHost(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}
