package proxycore

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"routenest/internal/accounts"
	"routenest/internal/buildinfo"
	"routenest/internal/compaction"
	"routenest/internal/httpapi"
	"routenest/internal/httpx"
	"routenest/internal/platform"
	"routenest/internal/providers"
	"routenest/internal/requestlog"
	"routenest/internal/routing"
	"routenest/internal/zen"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Listener lifecycle: the listen address, the HTTP server and its route table, and
// Start. Route handlers are registered in Start; see proxy.go for their bodies.

// 当前监听地址（Start 启动时赋值，供管理后台展示）。
var (
	ListenHost string
	ListenPort int
)

// HTTP server 实例与路由表（RestartListener 换地址重启时复用）。
var (
	ServerMux     *http.ServeMux
	CurrentServer *http.Server
	ServerMu      sync.Mutex
)

// RestartListener 用新地址重启 HTTP 监听。
// 注意：必须在 goroutine 中调用——Shutdown 会等待当前 HTTP 请求完成，
// 若在 admin handler 内同步调用会死锁。
func RestartListener(host string, port int) error {
	if host == "" {
		host = "127.0.0.1"
	}
	if !IsLoopbackHost(host) {
		return fmt.Errorf("non-loopback listener requires trusted-proxy/TLS configuration")
	}
	listenerLifecycleMu.Lock()
	defer listenerLifecycleMu.Unlock()
	ctx := listenerContextLocked()
	if err := ctx.Err(); err != nil {
		return err
	}
	addr := listenerAddress(host, port)
	ServerMu.Lock()
	old := CurrentServer
	mux := ServerMux
	oldHost, oldPort := ListenHost, ListenPort
	ServerMu.Unlock()
	if mux == nil {
		return fmt.Errorf("listener route table is unavailable")
	}
	if old != nil && host == oldHost && port == oldPort {
		return nil
	}

	rollback := func(cause error) error {
		if err := restoreListener(oldHost, oldPort, mux); err != nil {
			cause = fmt.Errorf("%w; rollback failed: %w", cause, err)
		}
		if lifecycle := activeListenerLifecycle; lifecycle != nil && lifecycle.server == nil {
			lifecycle.fail(cause)
		}
		return cause
	}

	if old != nil {
		shutdownCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := old.Shutdown(shutdownCtx)
		cancel()
		if err != nil {
			failure := fmt.Errorf("stop old listener: %w", err)
			if lifecycle := activeListenerLifecycle; lifecycle != nil {
				lifecycle.fail(failure)
			}
			return failure
		}
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return rollback(fmt.Errorf("bind new listener: %w", err))
	}
	server := newListenerServer(addr, mux, ctx)
	ServerMu.Lock()
	CurrentServer = server
	ListenHost = host
	ListenPort = listener.Addr().(*net.TCPAddr).Port
	ServerMu.Unlock()
	serving := serveListenerLocked(server, listener)
	readyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	err = serving.waitReady(readyCtx)
	cancel()
	if err != nil {
		_ = server.Close()
		return rollback(fmt.Errorf("new listener readiness failed: %w", err))
	}

	fmt.Println("")
	fmt.Println(strings.Repeat("=", 58))
	fmt.Printf("  Listener restarted: %s\n", listener.Addr())
	fmt.Println(strings.Repeat("=", 58))
	return nil
}

func restoreListener(host string, port int, mux http.Handler) error {
	ctx := listenerContextLocked()
	if err := ctx.Err(); err != nil {
		clearListenerLocked()
		return err
	}
	if host == "" || port <= 0 {
		clearListenerLocked()
		return nil
	}
	addr := listenerAddress(host, port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		clearListenerLocked()
		return err
	}
	server := newListenerServer(addr, mux, ctx)
	ServerMu.Lock()
	CurrentServer = server
	ListenHost = host
	ListenPort = port
	ServerMu.Unlock()
	serving := serveListenerLocked(server, listener)
	readyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := serving.waitReady(readyCtx); err != nil {
		_ = server.Close()
		clearListenerLocked()
		return err
	}
	return nil
}

// EffectiveAdminHost 返回管理后台/浏览器实际可用的访问地址：
// host 为空或通配地址（0.0.0.0 / ::）时展示回环 127.0.0.1，否则返回 host 本身。
func EffectiveAdminHost(host string) string {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	switch host {
	case "", "0.0.0.0", "::":
		return "127.0.0.1"
	}
	return host
}

func listenerAddress(host string, port int) string {
	return net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port))
}

// DetectLocalIPs 检测本机所有可用 IPv4 地址（排除回环、链路本地和未启用的网卡）。
func DetectLocalIPs() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	result := make([]string, 0, len(addrs))
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			result = append(result, v4.String())
		}
	}
	return result
}

// IsLoopbackHost 判断监听地址是否为回环（127.x / localhost），用于安全提示。
func IsLoopbackHost(host string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	switch host {
	case "", "localhost", "127.0.0.1":
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type chatRequest struct {
	Model               string          `json:"model"`
	Messages            json.RawMessage `json:"messages"`
	Stream              bool            `json:"stream,omitempty"`
	MaxTokens           int             `json:"max_tokens,omitempty"`
	MaxCompletionTokens int             `json:"max_completion_tokens,omitempty"`
	Tools               json.RawMessage `json:"tools,omitempty"`
	ToolChoice          json.RawMessage `json:"tool_choice,omitempty"`
	ReasoningEffort     string          `json:"reasoning_effort,omitempty"`
	ReasoningEffortAlt  string          `json:"routing.ReasoningEffort,omitempty"`
	Extra               map[string]any  `json:"-"`
}

// IsFreeModelEntry 判断模型是否免费（/models 过滤用）：
// Cost 直接标记 free，或 zen 来源且命中免费判定（种子白名单兜底）。

// Start serves the proxy on host:port. registerAdmin adds the admin console routes
// to the mux; the caller supplies it so proxycore does not depend on admin.
func Start(host string, port int, registerAdmin func(*http.ServeMux)) error {
	return StartWithContext(context.Background(), host, port, registerAdmin)
}

// StartWithContext is Start with a caller-owned lifecycle for cancellable
// background workers. The listener remains independently restartable.
func StartWithContext(ctx context.Context, host string, port int, registerAdmin func(*http.ServeMux)) error {
	if ctx == nil {
		return fmt.Errorf("listener context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if host == "" {
		host = "127.0.0.1"
	}
	listener, err := net.Listen("tcp", listenerAddress(host, port))
	if err != nil {
		return fmt.Errorf("bind listener: %w", err)
	}
	return startWithListener(ctx, listener, host, registerAdmin, nil)
}

func StartWithListener(ctx context.Context, listener net.Listener, registerAdmin func(*http.ServeMux), onReady func()) error {
	return startWithListener(ctx, listener, "", registerAdmin, onReady)
}

func startWithListener(ctx context.Context, listener net.Listener, host string, registerAdmin func(*http.ServeMux), onReady func()) error {
	if listener == nil {
		return fmt.Errorf("listener is nil")
	}
	defer listener.Close()
	if ctx == nil {
		return fmt.Errorf("listener context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || tcpAddr == nil || tcpAddr.Port <= 0 || tcpAddr.Port > 65535 {
		return fmt.Errorf("listener must have a bound TCP address")
	}
	if host == "" {
		var err error
		host, _, err = net.SplitHostPort(tcpAddr.String())
		if err != nil {
			return fmt.Errorf("listener address: %w", err)
		}
	}
	port := tcpAddr.Port
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopClose := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopClose()
	lifecycle, err := beginListenerLifecycle(ctx)
	if err != nil {
		return err
	}
	var modelRecheckDone, cooldownRecoveryDone <-chan struct{}
	defer func() {
		cancel()
		lifecycle.stop()
		if cooldownRecoveryDone != nil {
			<-cooldownRecoveryDone
		}
		if modelRecheckDone != nil {
			<-modelRecheckDone
		}
	}()

	log.Printf("Data directory: %s (set %s to override)", platform.CurrentDataDir(), platform.DataDirEnv)
	p := accounts.LoadPool()
	requestlog.Load()
	// 自定义 provider 声明的模型同步进池：模型管理页可见、可启停、参与自动回退
	providers.SyncModels()
	activeCount := 0
	for _, a := range p.Accounts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if a.Status == "active" {
			// Try to pre-warm tokens
			if a.AccessToken == "" || time.Now().UnixMilli() >= a.ExpiresAt {
				if err := accounts.RefreshAccountToken(a); err != nil {
					log.Printf("  Pre-warm failed for %s: %v", a.Email, err)
					continue
				}
			}
			activeCount++
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	log.Printf("Loaded %d active accounts from pool", activeCount)

	// 启动时异步同步一次 Cline 官方推荐模型（不阻塞启动）
	routing.StartModelSync()

	// §W3-C：已启用 provider 的上游模型清单后台自动检测（下架标记 + 新模型入队待审）
	modelRecheckDone = providers.StartModelRecheck(ctx)

	// opencode zen：定时同步免费模型列表 + 压缩会话状态清理
	if zen.GetConfig().Enabled {
		zen.StartModelsRefresher()
	}
	compaction.StartCleanup()

	mux := http.NewServeMux()

	health := httpapi.Health{
		Version:        func() string { return buildinfo.AppVersion },
		ActiveAccounts: func() int { return activeCount },
		RuntimeState:   providers.RuntimeStateHealth,
	}
	mux.HandleFunc("/v1/health", httpx.CORS(health.Handler))
	mux.HandleFunc("/health", httpx.CORS(health.Handler))
	readiness := httpapi.Readiness{AuthenticationStorage: accounts.PoolStorageError}
	mux.HandleFunc("/v1/ready", httpx.CORS(readiness.Handler))
	mux.HandleFunc("/ready", httpx.CORS(readiness.Handler))

	// Admin API (frontend + REST)
	if registerAdmin != nil {
		registerAdmin(mux)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	apiKeyHandler := (&httpapi.APIKeyAuth{
		Snapshot: accounts.ClientAuthSnapshot,
		Unauthorized: func(w http.ResponseWriter, r *http.Request) {
			httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{
				"error": map[string]string{
					"message": "invalid API key. Generate one at /admin/ or set x-api-key header",
					"type":    "auth_error",
				},
			})
		},
	}).Wrap

	modelsHandler := apiKeyHandler(func(w http.ResponseWriter, r *http.Request) {
		list := routing.BuildModelsList(liveConfig().EffectiveModelScope())
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"object": "list", "data": list})
	})
	mux.HandleFunc("/v1/models", modelsHandler)
	mux.HandleFunc("/models", modelsHandler)

	chatHandler := apiKeyHandler(newChatCompletionsHandler())
	mux.HandleFunc("/v1/chat/completions", withBodyLimit(liveConfig().MaxChatBodyBytes)(chatHandler))
	mux.HandleFunc("/chat/completions", withBodyLimit(liveConfig().MaxChatBodyBytes)(chatHandler))

	// Anthropic Messages API support
	anthropicHandler := apiKeyHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			httpx.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		handleAnthropicMessages(w, r)
	})
	mux.HandleFunc("/v1/messages", withBodyLimit(liveConfig().MaxMessagesBodyBytes)(anthropicHandler))
	mux.HandleFunc("/messages", withBodyLimit(liveConfig().MaxMessagesBodyBytes)(anthropicHandler))

	// Anthropic Messages API token counting (polyfilled)
	countTokensHandler := apiKeyHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			httpx.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		compaction.HandleCountTokens(w, r)
	})
	mux.HandleFunc("/v1/messages/count_tokens", withBodyLimit(liveConfig().MaxCountTokensBytes)(countTokensHandler))
	mux.HandleFunc("/messages/count_tokens", withBodyLimit(liveConfig().MaxCountTokensBytes)(countTokensHandler))

	// OpenAI Responses API support（所有上游：zen 免费模型 + Cline 账号池）
	responsesHandler := apiKeyHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			httpx.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		HandleResponses(w, r)
	})
	mux.HandleFunc("/v1/responses", withBodyLimit(liveConfig().MaxResponsesBodyBytes)(responsesHandler))
	mux.HandleFunc("/responses", withBodyLimit(liveConfig().MaxResponsesBodyBytes)(responsesHandler))

	addr := listenerAddress(host, port)
	server := newListenerServer(addr, mux, ctx)

	// 启动后台冷却恢复巡检
	cooldownRecoveryDone = routing.StartCooldownRecoveryWithContext(ctx)

	fmt.Println("")
	fmt.Println(strings.Repeat("=", 58))
	fmt.Printf("  RouteNest %s - No CLI Required\n", buildinfo.AppVersion)
	fmt.Println(strings.Repeat("=", 58))
	fmt.Printf("  http://%s\n", addr)
	fmt.Printf("  http://%s/v1\n", addr)
	if !IsLoopbackHost(host) {
		for _, ip := range DetectLocalIPs() {
			fmt.Printf("  http://%s:%d (LAN)\n", ip, port)
		}
		fmt.Println("  Non-loopback administration requires the configured canonical HTTPS and trusted-proxy boundary")
	}
	fmt.Println("  API Key: any value")
	fmt.Printf("  Model:   %s\n", routing.DefaultModel())
	fmt.Printf("  Accounts: %d total, %d active\n", len(accounts.LoadPool().Accounts), activeCount)
	if zc := zen.GetConfig(); zc.Enabled {
		fmt.Printf("  OpenCode: enabled (%s free models)\n", strings.TrimRight(zc.BaseURL, "/"))
	} else {
		fmt.Println("  OpenCode: disabled")
	}
	fmt.Println(strings.Repeat("=", 58))

	listenerLifecycleMu.Lock()
	if err := ctx.Err(); err != nil {
		listenerLifecycleMu.Unlock()
		return err
	}
	ServerMu.Lock()
	ListenHost = host
	ListenPort = port
	ServerMux = mux
	CurrentServer = server
	ServerMu.Unlock()
	serving := serveListenerLocked(server, listener)
	listenerLifecycleMu.Unlock()
	if err := serving.waitReady(ctx); err != nil {
		return err
	}
	if onReady != nil {
		onReady()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-lifecycle.result:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
}
