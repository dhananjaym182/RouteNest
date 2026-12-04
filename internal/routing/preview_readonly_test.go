package routing

import (
	"maps"
	"reflect"
	"testing"
	"time"

	"routenest/internal/domain"
)

func TestWeightedSnapshotReadOnlyDoesNotAdvanceCounters(t *testing.T) {
	old := plannerWeightState.current
	plannerWeightState.current = map[domain.OfferingKey]float64{}
	t.Cleanup(func() { plannerWeightState.current = old })

	instances := []domain.ProviderInstance{
		{ID: "a", Weight: 1, Enabled: true},
		{ID: "b", Weight: 1, Enabled: true},
	}
	offerings := []domain.ModelOffering{
		{ProviderID: "a", ModelID: "m", ProviderEnabled: true},
		{ProviderID: "b", ModelID: "m", ProviderEnabled: true},
	}
	created := map[domain.ProviderInstanceID]time.Time{"a": time.Unix(1, 0), "b": time.Unix(2, 0)}
	before := maps.Clone(plannerWeightState.current)

	first := snapshotWeightRanks(offerings, instances, created, true)
	afterPreview := maps.Clone(plannerWeightState.current)
	if !reflect.DeepEqual(before, afterPreview) {
		t.Fatalf("read-only ranking changed counters: before=%v after=%v", before, afterPreview)
	}
	second := snapshotWeightRanks(offerings, instances, created, true)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated read-only ranking = %v then %v", first, second)
	}

	_ = snapshotWeightRanks(offerings, instances, created, false)
	if reflect.DeepEqual(before, plannerWeightState.current) {
		t.Fatal("production ranking did not advance counters; test cannot detect the difference")
	}
}
