package providerstate

import (
	"context"
	"testing"
	"time"

	"routenest/internal/domain"
)

type countingBackend struct {
	inner *memoryBackend
	cas   int
}

func (b *countingBackend) Snapshot(ctx context.Context) (BackendSnapshot, error) {
	return b.inner.Snapshot(ctx)
}

func (b *countingBackend) CompareAndSwap(ctx context.Context, revision uint64, next BackendSnapshot) (bool, error) {
	b.cas++
	return b.inner.CompareAndSwap(ctx, revision, next)
}

func (b *countingBackend) Health() domain.RuntimeStateHealth { return b.inner.Health() }

func TestSnapshotReadOnlyDoesNotPersistLazyExpiry(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	backend := &countingBackend{inner: &memoryBackend{}}
	store := &Store{now: func() time.Time { return now }, backend: backend}
	scope := domain.AvailabilityScope{ProviderID: "preview-provider", ModelID: "preview-model"}
	observation := domain.AvailabilityObservation{
		Kind: domain.ObservationRateLimited, Scope: scope, Until: now.Add(time.Minute),
		Source: "readonly-test", Confidence: domain.ConfidenceExplicit,
	}
	if err := store.Apply(observation); err != nil {
		t.Fatal(err)
	}
	backend.cas = 0
	now = now.Add(2 * time.Minute)

	observations, err := store.SnapshotReadOnly(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(observations) != 0 {
		t.Fatalf("expired observation = %+v, want none", observations)
	}
	if backend.cas != 0 {
		t.Fatalf("read-only snapshot persisted %d change(s)", backend.cas)
	}

	_ = store.Snapshot("")
	if backend.cas == 0 {
		t.Fatal("production snapshot did not persist lazy expiry; test cannot detect the difference")
	}
}
