package zen

import (
	"testing"
	"time"

	"routenest/internal/domain"
	"routenest/internal/providerstate"
)

func TestZenProxyCooldownMirrorsEgressState(t *testing.T) {
	store := providerstate.NewStore(time.Now)
	if err := providerstate.Publish(store); err != nil {
		t.Fatal(err)
	}
	cooldownZenProxy(2, time.Minute)
	reasons := store.Blocking(domain.AvailabilityScope{ProviderID: "opencode", EgressID: "zen:2"})
	if len(reasons) != 1 || reasons[0].Kind != domain.ObservationRateLimited {
		t.Fatalf("shadow state = %+v", reasons)
	}
}

func TestResetRuntimeStateClearsOnlyTransientZenState(t *testing.T) {
	now := time.Now()
	store := providerstate.NewStore(func() time.Time { return now })
	if err := providerstate.Publish(store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = providerstate.Publish(providerstate.NewStore(time.Now)) })

	scope := domain.AvailabilityScope{
		ProviderID: "opencode", CredentialID: "opencode-session:test", ModelID: "model-free",
	}
	for _, observation := range []domain.AvailabilityObservation{
		{Kind: domain.ObservationQuotaExhausted, Scope: scope, Until: now.Add(time.Hour), Source: "test", Confidence: domain.ConfidenceExplicit},
		{Kind: domain.ObservationAuthExpired, Scope: scope, Source: "test", Confidence: domain.ConfidenceExplicit},
	} {
		if err := store.Apply(observation); err != nil {
			t.Fatal(err)
		}
	}

	ConfigMu.Lock()
	oldConfig := Config
	Config = &ConfigData{Proxies: []string{"http://proxy.example:8080"}, SessionIDs: []string{"ses_aaaaaaaaaaaaAAAAAAAAAAAAAA"}}
	ConfigMu.Unlock()
	TransportMu.Lock()
	oldClient := HTTPClient
	TransportMu.Unlock()
	zenPoolMu.Lock()
	oldStamp := zenPoolStamp
	zenPoolStamp = now
	zenPoolMu.Unlock()
	oldSessions := zenSessions.PoolSessions()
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
		TransportMu.Lock()
		HTTPClient = oldClient
		TransportMu.Unlock()
		zenPoolMu.Lock()
		zenPoolStamp = oldStamp
		zenPoolMu.Unlock()
		zenSessions.SetPool(oldSessions)
		StateMu.Lock()
		FailCount, FailUntil = oldFailCount, oldFailUntil
		StateMu.Unlock()
		zenProxyCooldownsMu.Lock()
		zenProxyCooldowns = oldCooldowns
		zenProxyCooldownsMu.Unlock()
	})

	removed, err := ResetRuntimeState()
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed observations = %d, want 1", removed)
	}
	if FailedNow() {
		t.Fatal("failover remained active")
	}
	if cooldowns := ProxyCooldownStatus(); len(cooldowns) != 0 {
		t.Fatalf("proxy cooldowns = %+v", cooldowns)
	}
	if sessions := zenSessions.PoolSessions(); len(sessions) != 1 || sessions[0] != "ses_aaaaaaaaaaaaAAAAAAAAAAAAAA" {
		t.Fatalf("sessions = %v", sessions)
	}
	blocking := store.Blocking(scope)
	if len(blocking) != 1 || blocking[0].Kind != domain.ObservationAuthExpired {
		t.Fatalf("remaining observations = %+v", blocking)
	}
}
