package zen

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"routenest/internal/config"
	"routenest/internal/domain"
	"routenest/internal/providerstate"
)

func TestSetConfigCheckedDoesNotPublishWhenPersistenceFails(t *testing.T) {
	ConfigMu.Lock()
	oldConfig := Config
	Config = DefaultConfig()
	ConfigMu.Unlock()
	oldResolver := DataPathResolver
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	DataPathResolver = func(string) string { return filepath.Join(blocker, "zen.json") }
	t.Cleanup(func() {
		ConfigMu.Lock()
		Config = oldConfig
		ConfigMu.Unlock()
		DataPathResolver = oldResolver
	})

	before := GetConfig()
	next := GetConfig()
	next.Compaction.Auto = !before.Compaction.Auto
	if err := SetConfigChecked(next); err == nil {
		t.Fatal("SetConfigChecked returned nil after the config save failed")
	}
	if got := GetConfig(); got.Compaction.Auto != before.Compaction.Auto {
		t.Fatalf("failed config save published auto=%v, want prior value %v", got.Compaction.Auto, before.Compaction.Auto)
	}
}

// GetConfig returns a private snapshot: editing it cannot change published
// state, so request-path readers never race with an admin update.
func TestGetConfigReturnsSnapshot(t *testing.T) {
	ConfigMu.Lock()
	old := Config
	Config = &config.Zen{Enabled: true, MaxConcurrency: 4, Proxies: []string{"http://a:1"}, ZenHeaders: map[string]string{"X": "1"}}
	ConfigMu.Unlock()
	t.Cleanup(func() {
		ConfigMu.Lock()
		Config = old
		ConfigMu.Unlock()
	})

	cfg := GetConfig()
	cfg.Enabled = false
	cfg.Proxies[0] = "http://changed:2"
	cfg.ZenHeaders["X"] = "2"

	again := GetConfig()
	if !again.Enabled || again.Proxies[0] != "http://a:1" || again.ZenHeaders["X"] != "1" {
		t.Fatalf("published config changed through a snapshot: %+v", again)
	}
}

// SetConfig clones its argument before publishing.
func TestSetConfigClonesArgument(t *testing.T) {
	ConfigMu.Lock()
	old := Config
	ConfigMu.Unlock()
	t.Cleanup(func() {
		ConfigMu.Lock()
		Config = old
		ConfigMu.Unlock()
	})

	next := DefaultConfig()
	next.Enabled = false
	next.Proxies = []string{"http://a:1"}
	SetConfig(next)
	next.Enabled = true
	next.Proxies[0] = "http://changed:2"

	got := GetConfig()
	if got.Enabled {
		t.Fatal("editing the SetConfig argument changed the published value")
	}
	if got.Proxies[0] != "http://a:1" {
		t.Fatalf("proxy slice changed after publish: %v", got.Proxies)
	}
}

func TestSetConfigKeepsFailoverOnUnrelatedChange(t *testing.T) {
	ConfigMu.Lock()
	oldConfig := Config
	Config = DefaultConfig()
	ConfigMu.Unlock()
	oldResolver := DataPathResolver
	dataPath := t.TempDir() + "/zen.json"
	DataPathResolver = func(string) string { return dataPath }
	StateMu.Lock()
	oldFailCount, oldFailUntil := FailCount, FailUntil
	failUntil := time.Now().Add(time.Hour)
	FailCount, FailUntil = 3, failUntil
	StateMu.Unlock()
	t.Cleanup(func() {
		ConfigMu.Lock()
		Config = oldConfig
		ConfigMu.Unlock()
		DataPathResolver = oldResolver
		StateMu.Lock()
		FailCount, FailUntil = oldFailCount, oldFailUntil
		StateMu.Unlock()
	})

	next := GetConfig()
	next.Compaction.Buffer++
	SetConfig(next)
	StateMu.Lock()
	defer StateMu.Unlock()
	if FailCount != 3 || !FailUntil.Equal(failUntil) {
		t.Fatalf("unrelated change reset failover: count=%d until=%v", FailCount, FailUntil)
	}
}

func TestSetConfigKeepsFailoverAndQuotaOnProxyStrategyChange(t *testing.T) {
	now := time.Now()
	store := providerstate.NewStore(func() time.Time { return now })
	if err := providerstate.Publish(store); err != nil {
		t.Fatal(err)
	}
	proxyScope := domain.AvailabilityScope{ProviderID: "opencode", EgressID: "zen:0"}
	if err := store.Apply(domain.AvailabilityObservation{
		Kind: domain.ObservationQuotaExhausted, Scope: proxyScope, Until: now.Add(time.Hour), Source: "retry-after", Confidence: domain.ConfidenceExplicit,
	}); err != nil {
		t.Fatal(err)
	}

	ConfigMu.Lock()
	oldConfig := Config
	Config = DefaultConfig()
	Config.Proxies = []string{"http://proxy.example:8080"}
	ConfigMu.Unlock()
	oldResolver := DataPathResolver
	dataPath := t.TempDir() + "/zen.json"
	DataPathResolver = func(string) string { return dataPath }
	StateMu.Lock()
	oldFailCount, oldFailUntil := FailCount, FailUntil
	failUntil := now.Add(time.Hour)
	FailCount, FailUntil = 3, failUntil
	StateMu.Unlock()
	t.Cleanup(func() {
		ConfigMu.Lock()
		Config = oldConfig
		ConfigMu.Unlock()
		DataPathResolver = oldResolver
		StateMu.Lock()
		FailCount, FailUntil = oldFailCount, oldFailUntil
		StateMu.Unlock()
		_ = providerstate.Publish(providerstate.NewStore(time.Now))
	})

	next := GetConfig()
	next.ProxyStrategy = "fill"
	SetConfig(next)
	StateMu.Lock()
	failCount, currentFailUntil := FailCount, FailUntil
	StateMu.Unlock()
	if failCount != 3 || !currentFailUntil.Equal(failUntil) {
		t.Fatalf("strategy change reset failover: count=%d until=%v", failCount, currentFailUntil)
	}
	if blocking := store.Blocking(proxyScope); len(blocking) != 1 || blocking[0].Kind != domain.ObservationQuotaExhausted {
		t.Fatalf("strategy change cleared quota evidence: %+v", blocking)
	}
}

func TestSetConfigResetsRuntimeAfterIdentityChange(t *testing.T) {
	now := time.Now()
	store := providerstate.NewStore(func() time.Time { return now })
	if err := providerstate.Publish(store); err != nil {
		t.Fatal(err)
	}
	scope := domain.AvailabilityScope{ProviderID: "opencode", CredentialID: "opencode-session:test", ModelID: "model-free"}
	proxyScope := domain.AvailabilityScope{ProviderID: "opencode", EgressID: "zen:0"}
	for _, observation := range []domain.AvailabilityObservation{
		{Kind: domain.ObservationQuotaExhausted, Scope: scope, Until: now.Add(time.Hour), Source: "test", Confidence: domain.ConfidenceExplicit},
		{Kind: domain.ObservationQuotaExhausted, Scope: proxyScope, Until: now.Add(time.Hour), Source: "retry-after", Confidence: domain.ConfidenceExplicit},
	} {
		if err := store.Apply(observation); err != nil {
			t.Fatal(err)
		}
	}

	ConfigMu.Lock()
	oldConfig := Config
	Config = DefaultConfig()
	ConfigMu.Unlock()
	oldResolver := DataPathResolver
	dataPath := t.TempDir() + "/zen.json"
	DataPathResolver = func(string) string { return dataPath }
	StateMu.Lock()
	oldFailCount, oldFailUntil := FailCount, FailUntil
	FailCount, FailUntil = 3, now.Add(time.Hour)
	StateMu.Unlock()
	zenProxyCooldownsMu.Lock()
	oldCooldowns := zenProxyCooldowns
	zenProxyCooldowns = map[int]time.Time{0: now.Add(time.Hour)}
	zenProxyCooldownsMu.Unlock()
	t.Cleanup(func() {
		ConfigMu.Lock()
		Config = oldConfig
		ConfigMu.Unlock()
		DataPathResolver = oldResolver
		StateMu.Lock()
		FailCount, FailUntil = oldFailCount, oldFailUntil
		StateMu.Unlock()
		zenProxyCooldownsMu.Lock()
		zenProxyCooldowns = oldCooldowns
		zenProxyCooldownsMu.Unlock()
		_ = providerstate.Publish(providerstate.NewStore(time.Now))
	})

	next := GetConfig()
	next.Proxies = []string{"http://proxy.example:8080"}
	SetConfig(next)
	if FailedNow() {
		t.Fatal("identity change retained failover state")
	}
	if cooldowns := ProxyCooldownStatus(); len(cooldowns) != 0 {
		t.Fatalf("identity change retained proxy cooldowns: %+v", cooldowns)
	}
	if blocking := store.Blocking(scope); len(blocking) != 1 || blocking[0].Kind != domain.ObservationQuotaExhausted {
		t.Fatalf("automatic refresh cleared quota evidence: %+v", blocking)
	}
	if blocking := store.Blocking(proxyScope); len(blocking) != 0 {
		t.Fatalf("automatic refresh retained stale proxy evidence: %+v", blocking)
	}
}
