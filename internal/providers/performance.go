package providers

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Latency evidence levels are deliberately conservative: a handful of
// successful calls is useful for an operator but is not a confident latency
// benchmark. Five successful latency samples is the minimum for "sufficient" so
// that the UI never presents a single call as a stable percentile.
const (
	ProviderLatencyEvidenceNone       = "none"
	ProviderLatencyEvidenceLimited    = "limited"
	ProviderLatencyEvidenceSufficient = "sufficient"

	providerLatencyMinimumSamples = 5
)

// ProviderPerformance is an observational projection of the existing
// provider/model quality ring. It never feeds routing decisions.
type ProviderPerformance struct {
	ProviderID      string  `json:"providerId"`
	TotalSamples    int     `json:"totalSamples"`
	SuccessSamples  int     `json:"successSamples"`
	FailureSamples  int     `json:"failureSamples"`
	LatencySamples  int     `json:"latencySamples"`
	SuccessRate     float64 `json:"successRate"`
	AvgLatencyMs    float64 `json:"avgLatencyMs"`
	P50LatencyMs    float64 `json:"p50LatencyMs"`
	P95LatencyMs    float64 `json:"p95LatencyMs"`
	LatencyEvidence string  `json:"latencyEvidence"`
	WindowMs        int64   `json:"windowMs"`
	LastSampleAt    string  `json:"lastSampleAt,omitempty"`
	LastFailureAt   string  `json:"lastFailureAt,omitempty"`
	ActiveCooldowns int     `json:"activeCooldowns"`
	BudgetBlocked   bool    `json:"budgetBlocked"`
	BudgetBlocks    int     `json:"budgetBlocks"`
}

type providerQualitySample struct {
	at    time.Time
	ok    bool
	latMS int64
}

type providerQualitySummary struct {
	TotalSamples    int
	SuccessSamples  int
	FailureSamples  int
	LatencySamples  int
	SuccessRate     float64
	AvgLatencyMS    float64
	P50LatencyMS    float64
	P95LatencyMS    float64
	LatencyEvidence string
	LastSampleAt    time.Time
	LastFailureAt   time.Time
	Recent          []int
}

// summarizeProviderQuality evaluates only samples inside the existing one-hour
// window. Last activity is still reported from the bounded ring when every
// sample has expired, so stale evidence is distinguishable from no evidence.
func summarizeProviderQuality(samples []providerQualitySample, now time.Time) providerQualitySummary {
	cut := now.Add(-providerScoreWindow)
	summary := providerQualitySummary{LatencyEvidence: ProviderLatencyEvidenceNone}
	current := make([]providerQualitySample, 0, len(samples))
	for _, sample := range samples {
		if sample.at.IsZero() {
			continue
		}
		if sample.at.After(summary.LastSampleAt) {
			summary.LastSampleAt = sample.at
		}
		if !sample.ok && sample.at.After(summary.LastFailureAt) {
			summary.LastFailureAt = sample.at
		}
		if sample.at.Before(cut) {
			continue
		}
		current = append(current, sample)
	}
	sort.SliceStable(current, func(i, j int) bool { return current[i].at.Before(current[j].at) })
	summary.TotalSamples = len(current)
	latencies := make([]int64, 0, len(current))
	for _, sample := range current {
		if sample.ok {
			summary.SuccessSamples++
			if sample.latMS >= 0 {
				latencies = append(latencies, sample.latMS)
			}
			continue
		}
		summary.FailureSamples++
	}
	if summary.TotalSamples > 0 {
		summary.SuccessRate = float64(summary.SuccessSamples) / float64(summary.TotalSamples)
	}
	summary.LatencySamples = len(latencies)
	if len(latencies) > 0 {
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		var sum int64
		for _, latency := range latencies {
			sum += latency
		}
		summary.AvgLatencyMS = float64(sum) / float64(len(latencies))
		summary.P50LatencyMS = percentileNearestRank(latencies, 0.50)
		summary.P95LatencyMS = percentileNearestRank(latencies, 0.95)
	}
	switch {
	case summary.LatencySamples >= providerLatencyMinimumSamples:
		summary.LatencyEvidence = ProviderLatencyEvidenceSufficient
	case summary.LatencySamples > 0:
		summary.LatencyEvidence = ProviderLatencyEvidenceLimited
	}
	if len(current) > providerRecentWindow {
		current = current[len(current)-providerRecentWindow:]
	}
	if len(current) > 0 {
		summary.Recent = make([]int, 0, len(current))
		for _, sample := range current {
			value := 0
			if sample.ok {
				value = 1
			}
			summary.Recent = append(summary.Recent, value)
		}
	}
	return summary
}

// percentileNearestRank returns the nearest-rank percentile of an ascending
// sample slice: the ceil(p*N)-th smallest value, clamped to [1,N]. It is
// deterministic for the fixed, bounded ring and makes no distributional
// assumptions. With one sample, p50 and p95 both equal that sample.
func percentileNearestRank(sorted []int64, percentile float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(percentile * float64(len(sorted))))
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return float64(sorted[rank-1])
}

// SnapshotProviderPerformance aggregates the bounded quality ring for every
// provider that has a sample or an existing health record. It is read-only and
// performs no upstream calls, quota admission or persistence.
func SnapshotProviderPerformance() []ProviderPerformance {
	now := time.Now()
	health := providerHealthSnapshot()

	scoreMu.Lock()
	byProvider := map[string][]providerQualitySample{}
	for key, score := range providerScores {
		if score == nil {
			continue
		}
		id := strings.SplitN(key, ":", 2)[0]
		if id == "" {
			continue
		}
		for _, outcome := range score.ring {
			if outcome.at.IsZero() {
				continue
			}
			byProvider[id] = append(byProvider[id], providerQualitySample{at: outcome.at, ok: outcome.ok, latMS: outcome.latMS})
		}
	}
	scoreMu.Unlock()

	ids := make(map[string]bool, len(health)+len(byProvider))
	for id := range health {
		ids[id] = true
	}
	for id := range byProvider {
		ids[id] = true
	}
	out := make([]ProviderPerformance, 0, len(ids))
	for id := range ids {
		summary := summarizeProviderQuality(byProvider[id], now)
		performance := ProviderPerformance{
			ProviderID:      id,
			TotalSamples:    summary.TotalSamples,
			SuccessSamples:  summary.SuccessSamples,
			FailureSamples:  summary.FailureSamples,
			LatencySamples:  summary.LatencySamples,
			SuccessRate:     summary.SuccessRate,
			AvgLatencyMs:    summary.AvgLatencyMS,
			P50LatencyMs:    summary.P50LatencyMS,
			P95LatencyMs:    summary.P95LatencyMS,
			LatencyEvidence: summary.LatencyEvidence,
			WindowMs:        providerScoreWindow.Milliseconds(),
		}
		if !summary.LastSampleAt.IsZero() {
			performance.LastSampleAt = summary.LastSampleAt.UTC().Format(time.RFC3339)
		}
		if !summary.LastFailureAt.IsZero() {
			performance.LastFailureAt = summary.LastFailureAt.UTC().Format(time.RFC3339)
		}
		if record := health[id]; record != nil {
			performance.ActiveCooldowns = len(record.Cooldowns)
			performance.BudgetBlocks = len(record.Blocks)
			performance.BudgetBlocked = performance.BudgetBlocks > 0
		}
		out = append(out, performance)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProviderID < out[j].ProviderID })
	return out
}
