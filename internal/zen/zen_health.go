package zen

import (
	"log"
	"sync"
	"time"

	"routenest/internal/domain"
	"routenest/internal/providerstate"
)

// ============ 限流防御状态机 ============

var (
	zenSem    chan struct{} // 并发信号量（防上游瞬时超限）
	FailCount int           // 连续失败计数
	FailUntil time.Time     // 故障转移截止时间
	StateMu   sync.Mutex
)

func rebuildZenSem() {
	n := GetConfig().MaxConcurrency
	if n <= 0 {
		n = 8
	}
	StateMu.Lock()
	zenSem = make(chan struct{}, n)
	StateMu.Unlock()
}

func markZenSuccess() {
	StateMu.Lock()
	FailCount = 0
	FailUntil = time.Time{}
	StateMu.Unlock()
}

// ResetFailover clears the failure counter and any armed failover window. It is
// for tests that must not inherit zen failure state from earlier tests.
func ResetFailover() {
	markZenSuccess()
}

// ResetRuntimeState clears retryable local Zen state so the next request probes
// the currently configured network path. Permanent auth and model evidence is
// retained, and any real upstream limit is recorded again by that probe.
func ResetRuntimeState() (int, error) {
	removed := 0
	if providerstate.HasDefault() {
		var err error
		removed, err = providerstate.Default().ClearCooldowns("opencode", "")
		if err != nil {
			return 0, err
		}
	}
	ResetFailover()
	resetZenProxyCooldowns()
	resetZenSessions()
	rebuildZenTransport()
	return removed, nil
}

func refreshZenRuntimeState(resetFailover, resetProxies, resetSessions bool) error {
	if resetProxies {
		resetZenProxyCooldowns()
	}
	if resetSessions {
		resetZenSessions()
	}
	rebuildZenTransport()
	if resetProxies {
		if err := clearZenProxyCooldownEvidence(); err != nil {
			return err
		}
	}
	if resetFailover {
		ResetFailover()
	}
	return nil
}

func clearZenProxyCooldownEvidence() error {
	if !providerstate.HasDefault() {
		return nil
	}
	_, err := providerstate.Default().ClearMatching("opencode", func(observation domain.AvailabilityObservation) bool {
		return observation.Scope.EgressID != "" && observation.Source != "configured_window" && resettableZenObservation(observation.Kind)
	})
	return err
}

func resettableZenObservation(kind domain.ObservationKind) bool {
	switch kind {
	case domain.ObservationRateLimited, domain.ObservationQuotaExhausted, domain.ObservationTransientFailure:
		return true
	default:
		return false
	}
}

func MarkFail() {
	cfg := GetConfig()
	// 故障转移关闭时不计数也不报警：否则会打出 “routing to cline pool” 的
	// 误导性日志，而实际路由（RouteModel）与降级（zenFailoverToCline）都会跳过。
	// 同时清掉已武装的窗口，确保 UI 的 “故障转移中” 状态立即消失。
	if !cfg.Failover {
		StateMu.Lock()
		FailCount = 0
		FailUntil = time.Time{}
		StateMu.Unlock()
		return
	}
	thr := cfg.FailoverCount
	if thr <= 0 {
		thr = 3
	}
	window := cfg.FailoverMinutes
	if window <= 0 {
		window = 5
	}
	StateMu.Lock()
	FailCount++
	if FailCount >= thr {
		FailUntil = time.Now().Add(time.Duration(window) * time.Minute)
		log.Printf("  zen failover armed: %d consecutive failures, routing to cline pool for %dm", FailCount, window)
	}
	StateMu.Unlock()
}

// FailedNow 当前是否处于故障转移窗口内。
func FailedNow() bool {
	StateMu.Lock()
	defer StateMu.Unlock()
	if FailUntil.IsZero() {
		return false
	}
	if time.Now().After(FailUntil) {
		FailCount = 0
		FailUntil = time.Time{}
		return false
	}
	return true
}

func rebuildZenSemLocked() {
	// Config is replaced atomically by SetConfig; read it under ConfigMu rather
	// than touching the exported variable directly.
	ConfigMu.Lock()
	n := 0
	if Config != nil {
		n = Config.MaxConcurrency
	}
	ConfigMu.Unlock()
	if n <= 0 {
		n = 8
	}
	zenSem = make(chan struct{}, n)
}
