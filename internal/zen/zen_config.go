package zen

import (
	"log"
	"slices"
	"sync"
	"time"

	"routenest/internal/config"
	"routenest/internal/platform"
	"routenest/internal/transport"
	"routenest/internal/upstream/openaicompat"
)

var (
	DataPathResolver    = func(name string) string { return platform.ResolveDataPath(name, nil) }
	BodyOptionsProvider = func() openaicompat.BodyOptions {
		return openaicompat.BodyOptions{MinMaxTokens: 16, DefaultMaxTokens: 32000}
	}
)

// ============================================================================
// opencode Zen 免费模型支持
// 按请求中的 model 自动分流：zen 免费模型 → https://opencode.ai/zen/v1；
// zen 付费模型 → 400 拒绝；其余 → Cline 账号池。
// zen 模型与 Cline 远程模型同存于 accounts.Pool.Models（Source="zen"），
// 同步采用全量替换：官方下架的模型自动移除，不会残留僵尸条目。
// ============================================================================

// APIBase 自 2026-10 中旬起免费模型只在 inference API 应答：
// /zen/v1 上的同款请求直接 403 FreeTierError（magpie zen-free 插件 0.1.6 实测）。
const APIBase = "https://opencode.ai/inference/v1"

// 请求日志中的上游标记
const (
	UpstreamCline    = "cline"
	UpstreamOpenCode = "opencode"
	UpstreamProvider = "provider"
)

// ============ zen 配置 ============

type CompactConfig = config.ZenCompact

type ConfigData = config.Zen

func DefaultConfig() *ConfigData {
	return config.DefaultZen(APIBase)
}

var (
	// Config is the published Zen configuration. Production code must only read
	// it through GetConfig (which returns a private snapshot) and replace it with
	// SetConfig. The variable stays exported for package tests that install a
	// fixture directly.
	Config   *ConfigData
	ConfigMu sync.Mutex
)

// cloneConfig returns a deep copy. Slices and maps are copied so a caller that
// edits the result cannot change the published configuration.
func cloneConfig(c *ConfigData) *ConfigData {
	if c == nil {
		return nil
	}
	out := *c
	out.Proxies = append([]string(nil), c.Proxies...)
	out.SessionIDs = append([]string(nil), c.SessionIDs...)
	if c.ZenHeaders != nil {
		out.ZenHeaders = make(map[string]string, len(c.ZenHeaders))
		for k, v := range c.ZenHeaders {
			out.ZenHeaders[k] = v
		}
	}
	if c.SessionAutoHarvest != nil {
		v := *c.SessionAutoHarvest
		out.SessionAutoHarvest = &v
	}
	return &out
}

// getConfigLocked returns the published configuration, loading it on first use.
// The caller must hold ConfigMu.
func getConfigLocked() *ConfigData {
	if Config == nil {
		path := DataPathResolver(config.ZenPath)
		cfg, err := config.LoadZen(path, APIBase)
		if err != nil {
			platform.BackupCorruptFile(path, err)
		}
		Config = cfg
	}
	return Config
}

// GetConfig returns a private snapshot of the configuration. Request-path
// readers cannot race with an update, and editing the result is a no-op until
// it is published with SetConfig.
func GetConfig() *ConfigData {
	ConfigMu.Lock()
	defer ConfigMu.Unlock()
	return cloneConfig(getConfigLocked())
}

// SetConfig 原子替换配置并持久化，重建信号量与 HTTP 传输层。
// It stores a clone, so the caller cannot mutate published state afterwards.
func SetConfig(c *ConfigData) {
	if err := SetConfigChecked(c); err != nil {
		log.Printf("zen config update failed: %v", err)
	}
}

// SetConfigChecked exposes runtime-refresh failures to administrative callers.
func SetConfigChecked(c *ConfigData) error {
	if c == nil {
		return nil
	}
	c = cloneConfig(c)
	c.NormalizeForSave(APIBase)
	ConfigMu.Lock()
	previous := cloneConfig(getConfigLocked())
	if err := config.SaveZen(DataPathResolver(config.ZenPath), c); err != nil {
		ConfigMu.Unlock()
		log.Printf("zen config save failed: %v", err)
		return err
	}
	Config = c
	ConfigMu.Unlock()
	// 关闭故障转移时立即解除已武装的窗口：否则 UI 仍显示“故障转移中”，
	// 反向降级 clineFailoverToZen 也会被旧窗口挡住直到超时。
	if !c.Failover {
		StateMu.Lock()
		FailCount = 0
		FailUntil = time.Time{}
		StateMu.Unlock()
	}
	resetProxies, resetSessions := zenRuntimeRefreshChanges(previous, c)
	if err := refreshZenRuntimeState(resetProxies || resetSessions, resetProxies, resetSessions); err != nil {
		if resetSessions {
			resetZenSessions()
		}
		if resetProxies {
			resetZenProxyCooldowns()
		}
		rebuildZenTransport()
		rebuildZenSem()
		return err
	}
	rebuildZenSem()
	return nil
}

func zenRuntimeRefreshChanges(previous, current *ConfigData) (bool, bool) {
	if previous == nil || current == nil {
		return previous != current, previous != current
	}
	resetProxies := previous.BaseURL != current.BaseURL || !slices.Equal(previous.Proxies, current.Proxies)
	resetSessions := previous.AutoHarvestSessions() != current.AutoHarvestSessions() || !slices.Equal(previous.SessionIDs, current.SessionIDs)
	return resetProxies, resetSessions
}

// ValidateProxyList 校验代理列表格式：支持 http/https/socks5/socks5h，必须含 host:port。
func ValidateProxyList(proxies []string) error {
	return transport.ValidateProxyList(proxies)
}
