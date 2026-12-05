package providers

import (
	"math"
	"sync"
	"testing"
	"time"
)

func TestSummarizeProviderQualityEmptyAndSingle(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	empty := summarizeProviderQuality(nil, now)
	if empty.TotalSamples != 0 || empty.LatencySamples != 0 || empty.LatencyEvidence != ProviderLatencyEvidenceNone {
		t.Fatalf("empty summary = %+v", empty)
	}
	if empty.P50LatencyMS != 0 || empty.P95LatencyMS != 0 {
		t.Fatalf("empty percentiles = %+v", empty)
	}

	one := summarizeProviderQuality([]providerQualitySample{{at: now.Add(-time.Minute), ok: true, latMS: 7}}, now)
	if one.TotalSamples != 1 || one.SuccessSamples != 1 || one.LatencySamples != 1 {
		t.Fatalf("single summary counts = %+v", one)
	}
	if one.P50LatencyMS != 7 || one.P95LatencyMS != 7 || one.AvgLatencyMS != 7 {
		t.Fatalf("single summary percentiles = %+v", one)
	}
	if one.LatencyEvidence != ProviderLatencyEvidenceLimited {
		t.Fatalf("single sample evidence = %q, want limited", one.LatencyEvidence)
	}
}

func TestSummarizeProviderQualityPercentilesAreNearestRank(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	samples := []providerQualitySample{
		{at: now.Add(-5 * time.Minute), ok: true, latMS: 50},
		{at: now.Add(-4 * time.Minute), ok: true, latMS: 10},
		{at: now.Add(-3 * time.Minute), ok: true, latMS: 40},
		{at: now.Add(-2 * time.Minute), ok: true, latMS: 20},
		{at: now.Add(-time.Minute), ok: true, latMS: 30},
	}
	got := summarizeProviderQuality(samples, now)
	if got.AvgLatencyMS != 30 || got.P50LatencyMS != 30 || got.P95LatencyMS != 50 {
		t.Fatalf("percentiles = avg %v p50 %v p95 %v, want 30/30/50", got.AvgLatencyMS, got.P50LatencyMS, got.P95LatencyMS)
	}
	if got.LatencyEvidence != ProviderLatencyEvidenceSufficient || len(got.Recent) != 5 {
		t.Fatalf("sufficient evidence = %+v", got)
	}
}

func TestSummarizeProviderQualityFiltersFailuresNegativeAndExpiredSamples(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	samples := []providerQualitySample{
		{at: now.Add(-30 * time.Minute), ok: false, latMS: 900},
		{at: now.Add(-20 * time.Minute), ok: true, latMS: 100},
		{at: now.Add(-10 * time.Minute), ok: true, latMS: -5},
		{at: now.Add(-time.Minute), ok: true, latMS: 200},
		{at: now.Add(-2 * time.Hour), ok: true, latMS: 999},
	}
	got := summarizeProviderQuality(samples, now)
	if got.TotalSamples != 4 || got.SuccessSamples != 3 || got.FailureSamples != 1 {
		t.Fatalf("counts = %+v", got)
	}
	if got.LatencySamples != 2 || got.AvgLatencyMS != 150 || got.P50LatencyMS != 100 || got.P95LatencyMS != 200 {
		t.Fatalf("valid latency stats = %+v", got)
	}
	if math.Abs(got.SuccessRate-0.75) > 0.0001 {
		t.Fatalf("success rate = %v", got.SuccessRate)
	}
	if !got.LastSampleAt.Equal(now.Add(-time.Minute)) {
		t.Fatalf("last sample = %v", got.LastSampleAt)
	}
	if !got.LastFailureAt.Equal(now.Add(-30 * time.Minute)) {
		t.Fatalf("last failure = %v", got.LastFailureAt)
	}
}

func TestSummarizeProviderQualityExpiredWindowKeepsStaleness(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	last := now.Add(-2 * time.Hour)
	got := summarizeProviderQuality([]providerQualitySample{{at: last, ok: true, latMS: 123}}, now)
	if got.TotalSamples != 0 || got.LatencyEvidence != ProviderLatencyEvidenceNone {
		t.Fatalf("expired sample counted as current: %+v", got)
	}
	if !got.LastSampleAt.Equal(last) {
		t.Fatalf("last sample = %v, want %v", got.LastSampleAt, last)
	}
	if got.SuccessRate != 0 || got.P50LatencyMS != 0 || got.P95LatencyMS != 0 {
		t.Fatalf("expired sample leaked into statistics: %+v", got)
	}
}

func TestSnapshotProviderPerformanceIsSafeUnderConcurrentRecording(t *testing.T) {
	scoreMu.Lock()
	previous := providerScores
	providerScores = map[string]*providerScore{}
	scoreMu.Unlock()
	t.Cleanup(func() {
		scoreMu.Lock()
		providerScores = previous
		scoreMu.Unlock()
	})

	const prov = "perf_concurrent"
	var group sync.WaitGroup
	for i := 0; i < 40; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			recordProviderOutcome(prov, "m", i%4 != 0, int64(i))
		}(i)
	}
	for i := 0; i < 40; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_ = SnapshotProviderPerformance()
		}()
	}
	group.Wait()

	found := false
	for _, item := range SnapshotProviderPerformance() {
		if item.ProviderID == prov {
			found = true
			if item.TotalSamples == 0 || item.TotalSamples > providerScoreRingSize {
				t.Fatalf("concurrent summary total = %d", item.TotalSamples)
			}
		}
	}
	if !found {
		t.Fatal("concurrent performance projection omitted the provider")
	}
}

func TestRoutingQualitySnapshotStillUsesTheExistingWindow(t *testing.T) {
	scoreMu.Lock()
	previous := providerScores
	providerScores = map[string]*providerScore{}
	scoreMu.Unlock()
	t.Cleanup(func() {
		scoreMu.Lock()
		providerScores = previous
		scoreMu.Unlock()
	})
	recordProviderOutcome("perf_quality_probe", "m", true, 10)
	recordProviderOutcome("perf_quality_probe", "m", true, 20)
	recordProviderOutcome("perf_quality_probe", "m", false, 30)
	rate, latency, ok := SnapshotQuality("perf_quality_probe", "m")
	if !ok || math.Abs(rate-(2.0/3.0)) > 0.0001 || latency != 15 {
		t.Fatalf("routing quality snapshot = rate %v latency %v hasSamples %v", rate, latency, ok)
	}
}
