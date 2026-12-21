package domain

import "time"

// SemanticOutcome classifies the logical result of a request attempt.
// HTTP status alone cannot establish logical success.
type SemanticOutcome string

const (
	// SemanticSuccess: upstream produced valid content and completed normally.
	SemanticSuccess SemanticOutcome = "success"
	// SemanticRetryable: no content produced, connection issues, timeouts - safe to retry with another model/account.
	SemanticRetryable SemanticOutcome = "retryable"
	// SemanticNonRetryable: invalid request, auth failure, model not found - do not retry.
	SemanticNonRetryable SemanticOutcome = "non_retryable"
	// SemanticCancelled: client disconnected, not a system failure.
	SemanticCancelled SemanticOutcome = "cancelled"
)

// AttemptLog records one upstream attempt during ordered combo fallback.
type AttemptLog struct {
	Model           string `json:"model"`
	UpstreamModelID string `json:"upstreamModelId,omitempty"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	ThinkingBudget  int    `json:"thinkingBudget,omitempty"`
	Order           int    `json:"order,omitempty"`
	Group           int    `json:"group"`
	Upstream        string `json:"upstream,omitempty"`
	Status          int    `json:"status,omitempty"`
	Outcome         string `json:"outcome"`
	DispatchOutcome string `json:"dispatchOutcome,omitempty"`
	Reason          string `json:"reason,omitempty"`
	DurationMs      int64  `json:"durationMs,omitempty"`
	Source          string `json:"source,omitempty"`
	Provider        string `json:"provider,omitempty"`
	ProviderName    string `json:"providerName,omitempty"`
	CredentialID    string `json:"credentialId,omitempty"`
	EgressID        string `json:"egressId,omitempty"`
}

// PlannerExclusionLog records why one provider-scoped offering was omitted
// from the immutable request plan.
type PlannerExclusionLog struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model"`
	Reason     string `json:"reason"`
}

// RequestLog is the persisted attribution record for one proxied request.
type RequestLog struct {
	ID           string    `json:"id"`
	StartedAt    time.Time `json:"startedAt"`
	FinishedAt   time.Time `json:"finishedAt"`
	AccountID    string    `json:"accountId"`
	AccountEmail string    `json:"accountEmail"`
	Protocol     string    `json:"protocol"`
	// Upstream is "cline", "opencode", or "provider".
	Upstream     string `json:"upstream,omitempty"`
	ProviderName string `json:"providerName,omitempty"`
	// ProviderID 是实际服务方自定义 provider 的 ID（仅 Upstream=="provider" 时归因，
	// 供月度 token 配额按 provider 归集）。
	ProviderID string `json:"providerId,omitempty"`
	// BudgetAttemptID is the durable custom-provider admission receipt used to
	// make final token accounting idempotent. It contains no credential data.
	BudgetAttemptID string `json:"budgetAttemptId,omitempty"`
	// ConnectionID and ConnectionEmail identify the serving login connection.
	ConnectionID    string `json:"connectionId,omitempty"`
	ConnectionEmail string `json:"connectionEmail,omitempty"`
	// Model is the effective model; RequestedModel keeps the original combo ID.
	Model           string          `json:"model"`
	Stream          bool            `json:"stream"`
	InputTokens     int64           `json:"inputTokens"`
	OutputTokens    int64           `json:"outputTokens"`
	CachedTokens    int64           `json:"cachedTokens"`
	TotalTokens     int64           `json:"totalTokens"`
	UsageAvailable  bool            `json:"usageAvailable"`
	DurationMs      int64           `json:"durationMs"`
	TTFTMs          int64           `json:"ttftMs"`
	OutputTPS       float64         `json:"outputTokensPerSecond"`
	Completed       bool            `json:"completed"`
	Error           string          `json:"error,omitempty"`
	SemanticOutcome SemanticOutcome `json:"semanticOutcome,omitempty"`
	// Combo attribution fields.
	RequestedModel           string                `json:"requestedModel,omitempty"`
	UpstreamModelID          string                `json:"upstreamModelId,omitempty"`
	RequestedReasoningEffort string                `json:"requestedReasoningEffort,omitempty"`
	RequestedThinkingBudget  int                   `json:"requestedThinkingBudget,omitempty"`
	ReasoningEffort          string                `json:"reasoningEffort,omitempty"`
	ThinkingBudget           int                   `json:"thinkingBudget,omitempty"`
	ComboID                  string                `json:"comboId,omitempty"`
	ComboName                string                `json:"comboName,omitempty"`
	FallbackUsed             bool                  `json:"fallbackUsed,omitempty"`
	FallbackCount            int                   `json:"fallbackCount,omitempty"`
	Attempts                 []AttemptLog          `json:"attempts,omitempty"`
	PlannerExclusions        []PlannerExclusionLog `json:"plannerExclusions,omitempty"`
	// ToolNames maps shortened Cline tool names back to originals. It is
	// intentionally excluded from JSON, matching the former unexported field.
	ToolNames map[string]string `json:"-"`
	// ContextSaver records the optional outbound compression outcome so savings
	// are attributable per request, model and provider.
	ContextSaver *ContextSaverReceipt `json:"contextSaver,omitempty"`
}

// ContextSaverReceipt is the persisted form of one compression attempt.
type ContextSaverReceipt struct {
	Engine               string   `json:"engine,omitempty"`
	EstimatedInputTokens int64    `json:"estimatedInputTokens,omitempty"`
	BytesBefore          int64    `json:"bytesBefore,omitempty"`
	BytesAfter           int64    `json:"bytesAfter,omitempty"`
	EstimatedTokensSaved int64    `json:"estimatedTokensSaved,omitempty"`
	MessagesCompressed   int      `json:"messagesCompressed,omitempty"`
	Filters              []string `json:"filters,omitempty"`
	Skipped              string   `json:"skipped,omitempty"`
	Error                string   `json:"error,omitempty"`
}
