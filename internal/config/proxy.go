package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"routenest/internal/domain"
	"routenest/internal/platform"
)

// ProxyPath is the data file holding global proxy settings and combos.
const ProxyPath = ".routenest-config.json"

// DispatchMode controls the reversible Phase 2 routing cutover. Shadow builds
// and compares the unified plan while retaining the legacy execution path;
// enforce executes that plan; legacy is the explicit rollback mode.
type DispatchMode string

const (
	DispatchModeLegacy  DispatchMode = "legacy"
	DispatchModeShadow  DispatchMode = "shadow"
	DispatchModeEnforce DispatchMode = "enforce"
)

func (mode DispatchMode) Valid() bool {
	switch mode {
	case DispatchModeLegacy, DispatchModeShadow, DispatchModeEnforce:
		return true
	default:
		return false
	}
}

func (mode DispatchMode) normalized() DispatchMode {
	if mode.Valid() {
		return mode
	}
	return DispatchModeShadow
}

// ModelScope is the administrator's model-scope policy: every model, free
// models only, or paid models only. It generalizes the original OnlyFree
// boolean, which is kept in sync for older readers and configurations.
type ModelScope string

const (
	ModelScopeAll  ModelScope = "all"
	ModelScopeFree ModelScope = "free"
	ModelScopePaid ModelScope = "paid"
)

func (scope ModelScope) Valid() bool {
	switch scope {
	case ModelScopeAll, ModelScopeFree, ModelScopePaid:
		return true
	default:
		return false
	}
}

// NormalizeModelScope parses a stored or submitted scope. An empty value is
// rejected here; configuration loading derives it from the legacy flag.
func NormalizeModelScope(raw string) (ModelScope, bool) {
	scope := ModelScope(strings.ToLower(strings.TrimSpace(raw)))
	if !scope.Valid() {
		return ModelScopeAll, false
	}
	return scope, true
}

// Proxy is the persisted global proxy configuration.
type Proxy struct {
	Strategy     string            `json:"strategy"`
	DispatchMode DispatchMode      `json:"dispatchMode"`
	Headers      map[string]string `json:"headers"`
	// ModelChain is the administrator-configured fallback order used when a
	// model is cooling down. Empty means the built-in free chain.
	ModelChain []string `json:"modelChain,omitempty"`
	// OnlyFree is the legacy free-only flag. It mirrors ModelScope == "free";
	// Normalize keeps the two in sync so older binaries and configurations keep
	// reading the value they understand.
	OnlyFree bool `json:"onlyFree"`
	// ModelScope decides which models may be listed and routed: all, free or
	// paid. An empty value in a stored file is derived from OnlyFree.
	ModelScope ModelScope `json:"modelScope,omitempty"`
	// Combos are named ordered fallback combinations stored in this file.
	Combos []domain.ModelCombo `json:"combos,omitempty"`
	// FreeRouteCombo is the explicit, editable replacement for the old hidden
	// free-model chain. A nil/empty value is projected as a visible but disabled
	// managed combo so the compatibility alias fails closed until reviewed.
	FreeRouteCombo *domain.ModelCombo `json:"freeRouteCombo,omitempty"`

	// MaxRequestBodyBytes rejects oversized client request bodies. Default 10MB.
	MaxRequestBodyBytes int64 `json:"maxRequestBodyBytes,omitempty"`
	// MaxChatBodyBytes overrides MaxRequestBodyBytes for /v1/chat/completions
	// and /chat/completions. Default 10MB when zero.
	MaxChatBodyBytes int64 `json:"maxChatBodyBytes,omitempty"`
	// MaxMessagesBodyBytes overrides MaxRequestBodyBytes for /v1/messages
	// and /messages. Default 10MB when zero.
	MaxMessagesBodyBytes int64 `json:"maxMessagesBodyBytes,omitempty"`
	// MaxResponsesBodyBytes overrides MaxRequestBodyBytes for /v1/responses
	// and /responses. Default 10MB when zero.
	MaxResponsesBodyBytes int64 `json:"maxResponsesBodyBytes,omitempty"`
	// MaxCountTokensBytes overrides MaxRequestBodyBytes for
	// /v1/messages/count_tokens and /messages/count_tokens. Default 1MB when zero.
	MaxCountTokensBytes int64 `json:"maxCountTokensBytes,omitempty"`
	// PassthroughHeaders forwards safe upstream response headers to clients.
	PassthroughHeaders bool `json:"passthroughHeaders,omitempty"`
	// NonstreamKeepaliveSeconds emits blank lines while a non-stream response
	// waits on the upstream. 0 disables.
	NonstreamKeepaliveSeconds int `json:"nonstreamKeepaliveSeconds,omitempty"`

	Retry             RetryPolicy           `json:"retry,omitempty"`
	Stream            StreamPolicy          `json:"stream,omitempty"`
	SessionAffinity   SessionAffinityPolicy `json:"sessionAffinity,omitempty"`
	RuntimeState      RuntimeStatePolicy    `json:"runtimeState"`
	ModelAliases      []ModelAlias          `json:"modelAliases,omitempty"`
	ExcludedModels    []string              `json:"excludedModels,omitempty"`
	RequestErrorRules []RequestErrorRule    `json:"requestErrorRules,omitempty"`

	// ProviderModelPrefixes binds compact client model namespaces to stable
	// provider IDs. Deleted provider bindings remain reserved to prevent reuse.
	ProviderModelPrefixes map[string]string `json:"providerModelPrefixes,omitempty"`

	// ContextSaver optionally compresses tool output before dispatch through a
	// local Headroom proxy. Disabled by default; every failure is fail-open.
	ContextSaver ContextSaver `json:"contextSaver,omitempty"`
}

// ContextSaver is the optional outbound context-compression policy.
type ContextSaver struct {
	Enabled bool `json:"enabled"`
	// Engine is "native" (in-process deterministic filters, no extra process)
	// or "headroom" (external local HTTP compressor). Empty means native.
	Engine string `json:"engine,omitempty"`
	// URL is the local or LAN Headroom proxy base. Only used by the headroom
	// engine. A full .../v1/compress URL is also accepted.
	URL       string `json:"url,omitempty"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
	// MinTokens skips compression until the estimated request size reaches this
	// token count. It is an estimated input-token gate, not a context window.
	MinTokens int `json:"minTokens,omitempty"`
	// MinBytes is the retired byte gate. Normalize migrates it to MinTokens
	// (bytes/4) and clears it so persisted configs stop carrying byte units.
	MinBytes int `json:"minBytes,omitempty"`
	// CompressUserMessages asks the compressor to compress user turns too. Off
	// by default: user intent should reach the model verbatim.
	CompressUserMessages bool `json:"compressUserMessages,omitempty"`
}

// ContextSaver engines.
const (
	ContextSaverEngineNative   = "native"
	ContextSaverEngineHeadroom = "headroom"
)

const (
	defaultContextSaverTimeoutMs    = 3000
	maxContextSaverTimeoutMs        = 30000
	defaultContextSaverMinTokens    = 500
	maxContextSaverMinTokens        = 4_000_000
	legacyContextSaverBytesPerToken = 4
)

// ContextSaverBypassParam is the transient params key set by ingress handlers
// when the client opts out for one request. It is never sent upstream.
const ContextSaverBypassParam = "__context_saver_off"

// BypassRequested consumes the per-request opt-out marker.
func (c *ContextSaver) BypassRequested(params map[string]any) bool {
	if params == nil {
		return false
	}
	v, ok := params[ContextSaverBypassParam]
	if !ok {
		return false
	}
	delete(params, ContextSaverBypassParam)
	off, _ := v.(bool)
	return off
}

// Normalize restores context-saver defaults and clamps limits.
func (c *ContextSaver) Normalize() {
	c.URL = strings.TrimSpace(c.URL)
	switch c.Engine {
	case ContextSaverEngineNative, ContextSaverEngineHeadroom:
	default:
		c.Engine = ContextSaverEngineNative
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = defaultContextSaverTimeoutMs
	}
	if c.TimeoutMs > maxContextSaverTimeoutMs {
		c.TimeoutMs = maxContextSaverTimeoutMs
	}
	if c.MinTokens <= 0 && c.MinBytes > 0 {
		c.MinTokens = c.MinBytes / legacyContextSaverBytesPerToken
		if c.MinTokens < 1 {
			c.MinTokens = 1
		}
	}
	if c.MinTokens <= 0 {
		c.MinTokens = defaultContextSaverMinTokens
	}
	if c.MinTokens > maxContextSaverMinTokens {
		c.MinTokens = maxContextSaverMinTokens
	}
	c.MinBytes = 0
}

// Validate rejects unsafe or unusable proxy targets. The URL is
// administrator-configured, so loopback/private hosts are expected; embedded
// credentials and non-HTTP schemes are not.
func (c *ContextSaver) Validate() error {
	if !c.Enabled || c.Engine == ContextSaverEngineNative {
		return nil
	}
	raw := strings.TrimSpace(c.URL)
	if raw == "" {
		return fmt.Errorf("contextSaver.url is required when context saver is enabled")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("contextSaver.url must be an http(s) URL")
	}
	if u.User != nil {
		return fmt.Errorf("contextSaver.url must not embed credentials")
	}
	return nil
}

// DefaultProxy returns the built-in proxy configuration.
func DefaultProxy() *Proxy {
	return &Proxy{
		Strategy:            "round_robin",
		DispatchMode:        DispatchModeShadow,
		RuntimeState:        DefaultRuntimeStatePolicy(),
		ContextSaver:        ContextSaver{Engine: ContextSaverEngineNative},
		MaxRequestBodyBytes: 10 << 20, // 10 MB
		Headers: map[string]string{
			"User-Agent":         "Cline/3.0.47",
			"HTTP-Referer":       "https://cline.bot",
			"X-Title":            "Cline",
			"X-IS-MULTIROOT":     "false",
			"X-CLIENT-TYPE":      "cline-cli",
			"X-CLIENT-VERSION":   "3.0.47",
			"X-PLATFORM":         "terminal",
			"X-PLATFORM-VERSION": "3.0.47",
			"X-CORE-VERSION":     "0.0.66",
		},
	}
}

// EffectiveModelScope returns the configured scope, deriving it from the legacy
// OnlyFree flag when ModelScope is empty.
func (c *Proxy) EffectiveModelScope() ModelScope {
	if c.ModelScope.Valid() {
		return c.ModelScope
	}
	if c.OnlyFree {
		return ModelScopeFree
	}
	return ModelScopeAll
}

// SetModelScope applies scope and keeps the legacy OnlyFree flag in sync.
func (c *Proxy) SetModelScope(scope ModelScope) {
	if !scope.Valid() {
		scope = ModelScopeAll
	}
	c.ModelScope = scope
	c.OnlyFree = scope == ModelScopeFree
}

// Normalize restores an unknown strategy and clamps policy values.
func (c *Proxy) Normalize() {
	c.DispatchMode = c.DispatchMode.normalized()
	c.RuntimeState.Normalize()
	c.SetModelScope(c.EffectiveModelScope())
	switch c.Strategy {
	case "round_robin", "weighted_round_robin", "fill", "random", "quality":
	default:
		c.Strategy = "round_robin"
	}
	if c.MaxRequestBodyBytes < 0 {
		c.MaxRequestBodyBytes = 0
	}
	if c.MaxChatBodyBytes < 0 {
		c.MaxChatBodyBytes = 0
	}
	if c.MaxMessagesBodyBytes < 0 {
		c.MaxMessagesBodyBytes = 0
	}
	if c.MaxResponsesBodyBytes < 0 {
		c.MaxResponsesBodyBytes = 0
	}
	if c.MaxCountTokensBytes < 0 {
		c.MaxCountTokensBytes = 0
	}
	if c.NonstreamKeepaliveSeconds < 0 {
		c.NonstreamKeepaliveSeconds = 0
	}
	if c.NonstreamKeepaliveSeconds > 300 {
		c.NonstreamKeepaliveSeconds = 300
	}
	c.Retry.Normalize()
	c.Stream.Normalize()
	c.SessionAffinity.Normalize()
	c.ContextSaver.Normalize()
	c.NormalizeModelPolicies()
}

// LoadProxy loads path over the built-in defaults so absent fields keep their
// default values. A decode error is returned with the partially decoded config
// so the caller can back up the corrupt file, matching the previous behavior.
func LoadProxy(path string) (*Proxy, error) {
	cfg := DefaultProxy()
	var decodeErr error
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, cfg); err != nil {
			decodeErr = err
		}
	}
	cfg.Normalize()
	return cfg, decodeErr
}

// SaveProxy persists cfg atomically.
func SaveProxy(path string, cfg *Proxy) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return platform.WriteFileAtomic(path, data, 0600)
}
