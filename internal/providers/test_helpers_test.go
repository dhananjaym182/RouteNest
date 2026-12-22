package providers

import (
	"context"
	"errors"
	"path/filepath"
	"routenest/internal/platform"
	"sync"
	"testing"
	"time"

	"routenest/internal/budget"
	"routenest/internal/domain"
)

type testBudgetBackend struct {
	mu     sync.Mutex
	states map[string]budget.State
}

func newTestBudgetBackend() *testBudgetBackend {
	return &testBudgetBackend{states: map[string]budget.State{}}
}

func (b *testBudgetBackend) Snapshot(ctx context.Context, providerID string) (budget.State, error) {
	if err := ctx.Err(); err != nil {
		return budget.State{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.states[providerID].Clone(), nil
}

func (b *testBudgetBackend) CheckAndRecord(ctx context.Context, command budget.AdmissionCommand) (budget.Admission, error) {
	if err := ctx.Err(); err != nil {
		return budget.Admission{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	state := b.states[command.ProviderID].Clone()
	receipt, err := budget.Admit(&state, command)
	if err != nil && !errors.Is(err, budget.ErrExhausted) {
		return budget.Admission{}, err
	}
	b.states[command.ProviderID] = state
	return receipt, err
}

func (b *testBudgetBackend) RecordTokens(ctx context.Context, event budget.TokenEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	state := b.states[event.ProviderID].Clone()
	if err := budget.Account(&state, event); err != nil {
		return err
	}
	b.states[event.ProviderID] = state
	return nil
}

func (b *testBudgetBackend) Health() domain.RuntimeStateHealth {
	return domain.RuntimeStateHealth{Backend: "memory", Ready: true, SingleNodeReady: true, Enforcement: "durable"}
}

func installTestBudget(t *testing.T, now func() time.Time) *testBudgetBackend {
	t.Helper()
	if now == nil {
		now = time.Now
	}
	previous := budget.Default()
	backend := newTestBudgetBackend()
	if err := budget.Publish(budget.NewStore(backend, nil, budget.Options{Now: now})); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = budget.Publish(previous) })
	return backend
}

func admitTestUsage(t *testing.T, provider CustomProvider, model, attemptID, eventID string, at time.Time, tokens int64) {
	t.Helper()
	if _, err := AdmitDispatch(context.Background(), provider, model, attemptID, at); err != nil {
		t.Fatal(err)
	}
	if err := RecordTokenUsage(provider.ID, attemptID, eventID, tokens); err != nil {
		t.Fatal(err)
	}
}

// privateTestDir returns a temp directory that already carries the private
// ACL/permissions the production data-directory checks expect. On Windows,
// EnvDataDir re-secures the directory on every resolve and panics when the
// ACL does not match, so test fixtures must secure their temp dirs up front.
func privateTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := platform.EnsurePrivateDir(dir); err != nil {
		t.Fatalf("secure private test directory: %v", err)
	}
	return dir
}

func installProviders(t *testing.T, provs ...*CustomProvider) {
	t.Helper()
	tmp := privateTestDir(t)
	t.Setenv(platform.DataDirEnv, tmp)
	Mu.Lock()
	oldPath, oldCooldownsPath := FilePath, CooldownsPath
	oldProviders, oldLoaded, oldCooldowns := CustomProviders, Loaded, Cooldowns
	FilePath = filepath.Join(tmp, ".routenest-providers.json")
	CooldownsPath = filepath.Join(tmp, ".routenest-providers-cooldowns.json")
	CustomProviders = append([]*CustomProvider(nil), provs...)
	Loaded = true
	Cooldowns = map[string]time.Time{}
	Mu.Unlock()
	familyStateMu.Lock()
	oldFamilyPath, oldFamilyLoaded, oldFamilyState := familyStatePath, familyStateLoaded, familyFamilies
	familyStatePath = filepath.Join(tmp, ".routenest-provider-families.json")
	familyStateLoaded = false
	familyFamilies = domain.NewProviderFamilyState()
	familyStateMu.Unlock()
	provRecheckMu.Lock()
	oldSyncPath, oldSyncState, oldOwner := providerSyncFilePath, providerRecheckStat, providerRuntimeStateOwner
	oldMiss, oldSyncLoaded := provRecheckMiss, provRecheckLoaded
	providerSyncFilePath = filepath.Join(tmp, ".routenest-providers-sync.json")
	providerRecheckStat = map[string]*providerRecheckState{}
	provRecheckMiss = map[string]map[string]int{}
	provRecheckLoaded = true
	providerRuntimeStateOwner = nil
	provRecheckMu.Unlock()
	t.Cleanup(func() {
		Mu.Lock()
		FilePath, CooldownsPath = oldPath, oldCooldownsPath
		CustomProviders, Loaded, Cooldowns = oldProviders, oldLoaded, oldCooldowns
		Mu.Unlock()
		familyStateMu.Lock()
		familyStatePath, familyStateLoaded, familyFamilies = oldFamilyPath, oldFamilyLoaded, oldFamilyState
		familyStateMu.Unlock()
		provRecheckMu.Lock()
		providerSyncFilePath, providerRecheckStat, providerRuntimeStateOwner = oldSyncPath, oldSyncState, oldOwner
		provRecheckMiss, provRecheckLoaded = oldMiss, oldSyncLoaded
		provRecheckMu.Unlock()
	})
	for _, provider := range provs {
		if provider != nil && (provider.ID == "cline" || provider.ID == "opencode") {
			return
		}
	}
	if err := EnsureProviderFamilies(); err != nil {
		t.Fatalf("initialize provider family test fixture: %v", err)
	}
	for _, provider := range provs {
		if provider == nil {
			continue
		}
		if saved := Find(provider.ID); saved != nil {
			*provider = *saved
		}
	}
}
