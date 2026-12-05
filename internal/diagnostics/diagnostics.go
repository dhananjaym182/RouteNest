// Package diagnostics turns already-collected RouteNest state into bounded,
// structured administrator diagnostics. It performs no I/O, no provider calls,
// no routing mutations, and never serializes raw exception text or credentials.
package diagnostics

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"routenest/internal/domain"
	"routenest/internal/providerstate"
	"routenest/internal/routing"
)

const (
	maxDiagnostics       = 60
	requestLogSampleSize = 200
	evidenceExampleLimit = 5
	evidenceValueLimit   = 240
)

type Severity string

const (
	SeverityHealthy     Severity = "healthy"
	SeverityInformation Severity = "information"
	SeverityWarning     Severity = "warning"
	SeverityCritical    Severity = "critical"
	SeverityUnknown     Severity = "unknown"
)

type EvidenceState string

const (
	EvidenceConfirmed EvidenceState = "confirmed"
	EvidenceObserved  EvidenceState = "observed"
	EvidenceStale     EvidenceState = "stale"
	EvidenceUnknown   EvidenceState = "unknown"
)

type Component string

const (
	ComponentGateway     Component = "gateway"
	ComponentClientAuth  Component = "client_auth"
	ComponentProviders   Component = "providers"
	ComponentModels      Component = "models"
	ComponentCredentials Component = "credentials"
	ComponentRouting     Component = "routing"
	ComponentLogs        Component = "request_logs"
)

type Destination string

const (
	DestinationHealth      Destination = "health"
	DestinationProviders   Destination = "providers"
	DestinationModels      Destination = "models"
	DestinationRouting     Destination = "routing"
	DestinationQuota       Destination = "quota"
	DestinationLogs        Destination = "logs"
	DestinationCredentials Destination = "credentials"
)

type Diagnostic struct {
	Code          string            `json:"code"`
	Severity      Severity          `json:"severity"`
	Component     Component         `json:"component"`
	Title         string            `json:"title"`
	Message       string            `json:"message"`
	EvidenceState EvidenceState     `json:"evidenceState"`
	Evidence      map[string]string `json:"evidence,omitempty"`
	Action        string            `json:"action,omitempty"`
	Destination   Destination       `json:"destination,omitempty"`
	Subpage       string            `json:"subpage,omitempty"`
}

type Counts struct {
	Critical    int `json:"critical"`
	Warning     int `json:"warning"`
	Unknown     int `json:"unknown"`
	Information int `json:"information"`
	Healthy     int `json:"healthy"`
}

type Coverage struct {
	ClientAuthentication string `json:"clientAuthentication"`
	Providers            string `json:"providers"`
	Offerings            string `json:"offerings"`
	Credentials          string `json:"credentials"`
	Availability         string `json:"availability"`
	Budget               string `json:"budget"`
	RequestLogs          string `json:"requestLogs"`
	RoutingPreview       string `json:"routingPreview"`
}

type Result struct {
	SnapshotAt      time.Time    `json:"snapshotAt"`
	Model           string       `json:"model,omitempty"`
	OverallSeverity Severity     `json:"overallSeverity"`
	Counts          Counts       `json:"counts"`
	Coverage        Coverage     `json:"coverage"`
	Diagnostics     []Diagnostic `json:"diagnostics"`
	Limitations     []string     `json:"limitations"`
}

// RoutingPolicy is the safe slice of the live routing configuration needed for
// explanations. It carries no headers, credentials, proxies or model payloads.
type RoutingPolicy struct {
	Strategy        string
	DispatchMode    string
	OnlyFree        bool
	SessionAffinity bool
}

// ProviderPerformance is the bounded, in-memory quality evidence supplied by the
// provider quality ring. It is observational only and never changes routing.
type ProviderPerformance struct {
	ProviderID     string
	TotalSamples   int
	SuccessSamples int
	LatencySamples int
	P95LatencyMS   float64
	LastSampleAt   time.Time
	LastFailureAt  time.Time
}

// Input is a read-only capture assembled by the HTTP adapter. Errors are used
// only to select an explicit unknown/unavailable diagnostic; they are never
// copied into the response.
type Input struct {
	Now                 time.Time
	Model               string
	CredentialsIncluded bool
	Runtime             domain.RuntimeStateHealth
	ClientAuthCount     int
	ClientAuthErr       error
	Instances           []domain.ProviderInstance
	InstancesErr        error
	Offerings           []domain.ModelOffering
	OfferingsErr        error
	Credentials         []domain.ProviderCredential
	CredentialsErr      error
	Observations        []domain.AvailabilityObservation
	ObservationsErr     error
	BudgetAvailable     bool
	BudgetExhausted     []domain.OfferingKey
	Preview             *routing.PreviewResult
	PreviewErrCode      string
	RequestLogs         []domain.RequestLog
	RequestLogsErr      error
	ProviderPerformance []ProviderPerformance
	Routing             RoutingPolicy
}

type analyzer struct {
	in        Input
	now       time.Time
	diags     []Diagnostic
	truncated int
}

// Analyze produces a deterministic, severity-ordered diagnostic result. It does
// not treat missing evidence as proof of health.
func Analyze(in Input) Result {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	a := &analyzer{in: in, now: now}
	a.gateway()
	a.clientAuthentication()
	a.providers()
	a.providerReliability()
	a.offerings()
	a.credentials()
	a.routingPolicy()
	a.availability()
	a.budget()
	a.preview()
	a.requestLogs()
	return a.finish()
}

func (a *analyzer) add(d Diagnostic) {
	if d.EvidenceState == "" {
		d.EvidenceState = EvidenceUnknown
	}
	d.Evidence = sanitizeEvidence(d.Evidence)
	a.diags = append(a.diags, d)
}

func (a *analyzer) gateway() {
	health := a.in.Runtime
	evidence := map[string]string{
		"backend":     textValue(health.Backend),
		"ready":       boolText(health.Ready),
		"degraded":    boolText(health.Degraded),
		"stale":       boolText(health.Stale),
		"enforcement": textValue(health.Enforcement),
	}
	if health.Reason != "" {
		evidence["reason"] = textValue(health.Reason)
	}
	if !health.Ready {
		a.add(Diagnostic{
			Code: "gateway_runtime_not_ready", Severity: SeverityCritical, Component: ComponentGateway,
			Title: "Routing state is not ready", Message: "The server cannot currently read the durable routing state used to enforce cooldowns, budgets and fallback. Routing may fail closed or rely on incomplete state.",
			EvidenceState: EvidenceUnknown, Evidence: evidence,
			Action: "Review the runtime-state backend and its storage, then retry diagnostics.", Destination: DestinationProviders,
		})
		return
	}
	if health.Stale {
		a.add(Diagnostic{
			Code: "gateway_runtime_stale", Severity: SeverityWarning, Component: ComponentGateway,
			Title: "Routing-state evidence is stale", Message: "The routing state backend is readable, but its latest successful read is older than the configured freshness window. Availability and budget evidence may not describe current conditions.",
			EvidenceState: EvidenceStale, Evidence: evidence,
			Action: "Review the runtime-state backend and refresh before making routing changes.", Destination: DestinationProviders,
		})
		return
	}
	if health.Degraded {
		a.add(Diagnostic{
			Code: "gateway_runtime_degraded", Severity: SeverityWarning, Component: ComponentGateway,
			Title: "Routing state is degraded", Message: "The routing state backend reported degraded durability or enforcement. The gateway can route, but recent state may be incomplete.",
			EvidenceState: EvidenceConfirmed, Evidence: evidence,
			Action: "Review the runtime-state backend and its storage.", Destination: DestinationProviders,
		})
		return
	}
	if health.Enforcement == "best_effort" {
		a.add(Diagnostic{
			Code: "gateway_runtime_best_effort", Severity: SeverityWarning, Component: ComponentGateway,
			Title: "Routing enforcement is best effort", Message: "The active runtime-state policy records state on a best-effort basis and cannot guarantee durable enforcement across restarts or replicas.",
			EvidenceState: EvidenceConfirmed, Evidence: evidence,
			Action: "Review the runtime-state deployment policy if durable enforcement is required.", Destination: DestinationProviders,
		})
		return
	}
	a.add(Diagnostic{
		Code: "gateway_runtime_ready", Severity: SeverityHealthy, Component: ComponentGateway,
		Title: "Routing state is ready", Message: "Durable routing state is readable and the active enforcement policy is operating normally.",
		EvidenceState: EvidenceConfirmed, Evidence: evidence,
		Destination: DestinationProviders,
	})
}

func (a *analyzer) clientAuthentication() {
	switch {
	case a.in.ClientAuthErr != nil:
		a.add(Diagnostic{
			Code: "client_auth_storage_unavailable", Severity: SeverityCritical, Component: ComponentClientAuth,
			Title: "Client authentication storage is unavailable", Message: "The account-pool storage that owns client API keys cannot be read. Inference endpoints fail closed instead of silently accepting anonymous requests.",
			EvidenceState: EvidenceUnknown,
			Action:        "Restore or repair the account-pool storage, then restart RouteNest.", Destination: DestinationCredentials, Subpage: "client-keys",
		})
	case a.in.ClientAuthCount == 0:
		a.add(Diagnostic{
			Code: "client_auth_open", Severity: SeverityWarning, Component: ComponentClientAuth,
			Title: "Client authentication is intentionally open", Message: "No client API keys are configured. Inference endpoints currently accept requests without a client key. This is the existing compatibility behavior, not a storage failure.",
			EvidenceState: EvidenceConfirmed,
			Action:        "Create a client API key unless anonymous access is intentional.", Destination: DestinationCredentials, Subpage: "client-keys",
		})
	default:
		a.add(Diagnostic{
			Code: "client_auth_configured", Severity: SeverityHealthy, Component: ComponentClientAuth,
			Title: "Client authentication is configured", Message: "At least one client API key is configured. Inference endpoints require a valid client key.",
			EvidenceState: EvidenceConfirmed,
			Destination:   DestinationCredentials, Subpage: "client-keys",
		})
	}
}

func (a *analyzer) providers() {
	if a.in.InstancesErr != nil {
		a.add(Diagnostic{
			Code: "providers_data_unavailable", Severity: SeverityUnknown, Component: ComponentProviders,
			Title: "Provider configuration is unavailable", Message: "The provider-instance projection could not be read, so provider readiness and eligibility cannot be assessed.",
			EvidenceState: EvidenceUnknown,
			Action:        "Check the server logs and the provider configuration, then retry diagnostics.", Destination: DestinationProviders,
		})
		return
	}
	enabled, disabled := 0, 0
	for _, instance := range a.in.Instances {
		if instance.Enabled {
			enabled++
		} else {
			disabled++
		}
	}
	switch {
	case len(a.in.Instances) == 0:
		a.add(Diagnostic{
			Code: "providers_none_configured", Severity: SeverityCritical, Component: ComponentProviders,
			Title: "No provider is configured", Message: "No provider instance exists, so RouteNest has no upstream to route requests to.",
			EvidenceState: EvidenceConfirmed,
			Action:        "Connect a provider, configure its credentials and import at least one model.", Destination: DestinationProviders,
		})
	case enabled == 0:
		a.add(Diagnostic{
			Code: "providers_none_enabled", Severity: SeverityCritical, Component: ComponentProviders,
			Title: "No provider is enabled", Message: "Provider instances exist, but every one is disabled, so no inference route can be selected.",
			EvidenceState: EvidenceConfirmed, Evidence: map[string]string{"configured": intText(len(a.in.Instances)), "disabled": intText(disabled)},
			Action: "Enable at least one provider with eligible models.", Destination: DestinationProviders,
		})
	default:
		a.add(Diagnostic{
			Code: "providers_ready", Severity: SeverityHealthy, Component: ComponentProviders,
			Title: "Providers are configured", Message: "At least one provider instance is enabled.",
			EvidenceState: EvidenceConfirmed,
			Evidence:      map[string]string{"configured": intText(len(a.in.Instances)), "enabled": intText(enabled), "disabled": intText(disabled)},
			Destination:   DestinationProviders,
		})
	}
}

func (a *analyzer) providerReliability() {
	performance := make(map[string]ProviderPerformance, len(a.in.ProviderPerformance))
	for _, item := range a.in.ProviderPerformance {
		if item.ProviderID != "" {
			performance[item.ProviderID] = item
		}
	}
	state := EvidenceObserved
	if a.in.Runtime.Stale || a.in.Runtime.Degraded || !a.in.Runtime.Ready {
		state = EvidenceStale
	}

	// A documented screening rule: at least three recent outcomes and fewer than
	// half successful is an elevated failure rate. It is evidence, not a routing
	// exclusion, and never changes provider ordering.
	failing := map[string]bool{}
	for id, item := range performance {
		if item.TotalSamples >= 3 && item.SuccessSamples*2 < item.TotalSamples {
			failing[id] = true
		}
	}
	if len(failing) > 0 {
		a.add(Diagnostic{
			Code: "providers_reliability_failure_rate", Severity: SeverityWarning, Component: ComponentProviders,
			Title:         "Recent provider failure rate is elevated",
			Message:       "One or more providers have at least three recent outcomes and fewer than half succeeded. This is observed quality evidence, not a routing exclusion.",
			EvidenceState: state,
			Evidence: map[string]string{
				"providers": listText(sortedSet(failing)),
				"rule":      "at least 3 outcomes and success rate below 50%",
				"window":    "1h",
			},
			Action: "Review Provider Health and request logs, then check cooldowns, quotas and credentials.", Destination: DestinationProviders,
		})
	}

	// Zero samples are explicitly unknown, never healthy.
	insufficient := map[string]bool{}
	for _, instance := range a.in.Instances {
		if !instance.Enabled {
			continue
		}
		id := string(instance.ID)
		if performance[id].TotalSamples < 3 {
			insufficient[id] = true
		}
	}
	if len(insufficient) > 0 {
		a.add(Diagnostic{
			Code: "providers_reliability_samples_insufficient", Severity: SeverityInformation, Component: ComponentProviders,
			Title:         "Reliability samples are insufficient",
			Message:       "Some enabled providers have fewer than three recent outcomes. Their health is unknown rather than proven healthy.",
			EvidenceState: EvidenceUnknown,
			Evidence: map[string]string{
				"providers":         listText(sortedSet(insufficient)),
				"minimumSamples":    "3",
				"measurementWindow": "1h",
			},
			Action: "Request the affected models or test the provider before treating its reliability as verified.", Destination: DestinationProviders,
		})
	}

	stale := map[string]bool{}
	for id, item := range performance {
		if item.TotalSamples == 0 && !item.LastSampleAt.IsZero() {
			stale[id] = true
		}
	}
	if len(stale) > 0 {
		a.add(Diagnostic{
			Code: "providers_performance_stale", Severity: SeverityInformation, Component: ComponentProviders,
			Title:         "Provider performance evidence is stale",
			Message:       "Some providers have no outcome in the current one-hour window; the last observed activity is older than that window.",
			EvidenceState: EvidenceStale, Evidence: map[string]string{"providers": listText(sortedSet(stale)), "window": "1h"},
			Action: "Send a request before relying on these timing or success-rate observations.", Destination: DestinationProviders,
		})
	}

	// Relative latency rule: only when at least three providers have five or more
	// successful latency samples, compare each p95 with twice the cross-provider
	// median p95. With too few comparable providers no "slow" claim is made.
	comparable := make([]ProviderPerformance, 0, len(performance))
	for _, item := range performance {
		if item.LatencySamples >= 5 && item.P95LatencyMS > 0 {
			comparable = append(comparable, item)
		}
	}
	if len(comparable) >= 3 {
		sort.Slice(comparable, func(i, j int) bool { return comparable[i].P95LatencyMS < comparable[j].P95LatencyMS })
		median := comparable[len(comparable)/2].P95LatencyMS
		threshold := median * 2
		high := map[string]bool{}
		for _, item := range comparable {
			if item.P95LatencyMS > threshold {
				high[item.ProviderID] = true
			}
		}
		if len(high) > 0 {
			a.add(Diagnostic{
				Code: "providers_latency_high", Severity: SeverityInformation, Component: ComponentProviders,
				Title:         "Some providers are slower than their peers",
				Message:       "A provider's p95 successful-call latency exceeds twice the cross-provider median p95. This is informational only; RouteNest has no universal latency threshold and does not exclude routes for it.",
				EvidenceState: state,
				Evidence: map[string]string{
					"providers":       listText(sortedSet(high)),
					"comparison":      "p95 above 2x the cross-provider median p95",
					"medianP95Ms":     fmt.Sprintf("%.0f", median),
					"thresholdP95Ms":  fmt.Sprintf("%.0f", threshold),
					"comparableCount": intText(len(comparable)),
					"window":          "1h",
				},
				Action: "Compare the provider's recent timings with request logs before changing routing.", Destination: DestinationProviders,
			})
		}
	}
}

func (a *analyzer) offerings() {
	if a.in.OfferingsErr != nil {
		a.add(Diagnostic{
			Code: "offerings_data_unavailable", Severity: SeverityUnknown, Component: ComponentModels,
			Title: "Model offerings are unavailable", Message: "The provider-scoped model offering projection could not be read, so model eligibility cannot be assessed.",
			EvidenceState: EvidenceUnknown,
			Action:        "Check the server logs and model storage, then retry diagnostics.", Destination: DestinationModels,
		})
		return
	}
	active, disabled, delisted, inactive, providerDisabled := 0, 0, 0, 0, 0
	for _, offering := range a.in.Offerings {
		if offering.ProviderEnabled && !offering.Disabled && !offering.Delisted && (offering.Status == "" || offering.Status == "active") {
			active++
			continue
		}
		if !offering.ProviderEnabled {
			providerDisabled++
		}
		if offering.Disabled {
			disabled++
		}
		if offering.Delisted {
			delisted++
		}
		if offering.Status != "" && offering.Status != "active" {
			inactive++
		}
	}
	restricted := map[string]string{
		"providerDisabled": intText(providerDisabled), "disabled": intText(disabled),
		"delisted": intText(delisted), "inactive": intText(inactive),
	}
	switch {
	case len(a.in.Offerings) == 0:
		a.add(Diagnostic{
			Code: "offerings_none_configured", Severity: SeverityCritical, Component: ComponentModels,
			Title: "No model offering is configured", Message: "No provider-scoped model offering exists, so no inference route can be selected.",
			EvidenceState: EvidenceConfirmed,
			Action:        "Import or add models for an enabled provider.", Destination: DestinationModels,
		})
	case active == 0:
		a.add(Diagnostic{
			Code: "offerings_none_active", Severity: SeverityCritical, Component: ComponentModels,
			Title: "No model offering is eligible", Message: "Model offerings exist, but every one is disabled, delisted, inactive or attached to a disabled provider.",
			EvidenceState: EvidenceConfirmed, Evidence: restricted,
			Action: "Enable a provider or model, or restore an offering that is still served upstream.", Destination: DestinationModels,
		})
	default:
		a.add(Diagnostic{
			Code: "offerings_ready", Severity: SeverityHealthy, Component: ComponentModels,
			Title: "Model offerings are available", Message: "At least one provider-scoped model offering is currently eligible for routing.",
			EvidenceState: EvidenceConfirmed,
			Evidence:      map[string]string{"active": intText(active), "configured": intText(len(a.in.Offerings))},
			Destination:   DestinationModels,
		})
		if disabled+delisted+inactive+providerDisabled > 0 {
			a.add(Diagnostic{
				Code: "offerings_restricted", Severity: SeverityInformation, Component: ComponentModels,
				Title: "Some model offerings are restricted", Message: "Some offerings cannot currently be routed because they are disabled, delisted, inactive or attached to a disabled provider.",
				EvidenceState: EvidenceConfirmed, Evidence: restricted,
				Action: "Review model and provider state if these offerings should be routable.", Destination: DestinationModels,
			})
		}
	}
	if active == 0 {
		return
	}
	evidenceCounts := map[domain.CapabilityEvidenceClass]int{}
	unverified := 0
	for _, offering := range a.in.Offerings {
		if !(offering.ProviderEnabled && !offering.Disabled && !offering.Delisted && (offering.Status == "" || offering.Status == "active")) {
			continue
		}
		evidence := offering.CapabilityEvidence().Access.Evidence
		evidenceCounts[evidence]++
		if evidence != domain.CapabilityEvidenceVerified {
			unverified++
		}
	}
	if unverified > 0 {
		a.add(Diagnostic{
			Code: "offerings_capability_evidence_unverified", Severity: SeverityInformation, Component: ComponentModels,
			Title:         "Some model capability evidence is unverified",
			Message:       "Some active offerings have access/capability metadata that is declared, set manually or unknown. Only verified evidence should be treated as proven; unknown pricing or allowance is never treated as free.",
			EvidenceState: EvidenceObserved,
			Evidence: map[string]string{
				"active":     intText(active),
				"unverified": intText(unverified),
				"verified":   intText(evidenceCounts[domain.CapabilityEvidenceVerified]),
				"declared":   intText(evidenceCounts[domain.CapabilityEvidenceDeclared]),
				"manual":     intText(evidenceCounts[domain.CapabilityEvidenceManual]),
				"unknown":    intText(evidenceCounts[domain.CapabilityEvidenceUnknown]),
			},
			Action: "Review capability evidence on Models before relying on free-tier or modality claims.", Destination: DestinationModels,
		})
	}
}

func (a *analyzer) credentials() {
	if !a.in.CredentialsIncluded {
		a.add(Diagnostic{
			Code: "credentials_restricted", Severity: SeverityInformation, Component: ComponentCredentials,
			Title: "Credential evidence is restricted", Message: "Credential status is hidden because this administrator does not have credential-management permission. Provider and route checks still use server-side credentials without exposing them.",
			EvidenceState: EvidenceUnknown,
			Action:        "Ask an administrator with credential permission to review credentials if an issue is suspected.", Destination: DestinationCredentials,
		})
		return
	}
	if a.in.CredentialsErr != nil {
		a.add(Diagnostic{
			Code: "credentials_data_unavailable", Severity: SeverityUnknown, Component: ComponentCredentials,
			Title: "Credential evidence is unavailable", Message: "The redacted credential registry could not be read, so missing, expired or cooling credentials cannot be assessed.",
			EvidenceState: EvidenceUnknown,
			Action:        "Check the server logs and credential storage, then retry diagnostics.", Destination: DestinationCredentials,
		})
		return
	}
	if len(a.in.Credentials) == 0 {
		a.add(Diagnostic{
			Code: "credentials_none_configured", Severity: SeverityInformation, Component: ComponentCredentials,
			Title: "No credentials are configured", Message: "The visible credential registry is empty. Providers or routes that require a credential will be unavailable; public or unauthenticated endpoints may still work.",
			EvidenceState: EvidenceUnknown,
			Action:        "Connect credentials for any provider that requires authentication.", Destination: DestinationCredentials,
		})
		return
	}
	var missingSecret, expired, inactive, cooling int
	providers := map[string]bool{}
	statuses := map[string]int{}
	var earliest time.Time
	for _, credential := range a.in.Credentials {
		if !credential.SecretConfigured && credential.Kind != domain.CredentialPublic {
			missingSecret++
			addCredentialProviders(providers, credential)
		}
		if credentialExpired(credential, a.now) {
			expired++
			addCredentialProviders(providers, credential)
			earliest = earlier(earliest, credential.ExpiresAt)
		} else if credential.Status == "disabled" || credential.Status == "reauth_required" {
			inactive++
			addCredentialProviders(providers, credential)
			statuses[textValue(credential.Status)]++
		}
		if until, ok := credentialCoolingUntil(credential, a.now); ok {
			cooling++
			addCredentialProviders(providers, credential)
			earliest = earlier(earliest, until)
		}
	}
	examples := map[string]string{"providers": listText(providerIDStrings(providers))}
	if !earliest.IsZero() {
		examples["earliest"] = earliest.UTC().Format(time.RFC3339)
	}
	if missingSecret > 0 {
		a.add(Diagnostic{
			Code: "credentials_missing_secret", Severity: SeverityWarning, Component: ComponentCredentials,
			Title: "Credential material is missing", Message: "Some configured credentials no longer contain the secret material their provider needs. Those routes cannot authenticate until the credential is repaired or reconnected.",
			EvidenceState: EvidenceConfirmed, Evidence: withCount(examples, "count", missingSecret),
			Action: "Reconnect or replace the affected credentials.", Destination: DestinationCredentials,
		})
	}
	if expired > 0 {
		a.add(Diagnostic{
			Code: "credentials_expired", Severity: SeverityWarning, Component: ComponentCredentials,
			Title: "Credentials are expired", Message: "Some credentials are expired and cannot refresh themselves. Routes bound only to those credentials cannot authenticate.",
			EvidenceState: EvidenceConfirmed, Evidence: withCount(examples, "count", expired),
			Action: "Reauthenticate the affected credentials.", Destination: DestinationCredentials,
		})
	}
	if inactive > 0 {
		a.add(Diagnostic{
			Code: "credentials_inactive", Severity: SeverityWarning, Component: ComponentCredentials,
			Title: "Credentials require attention", Message: "Some credentials are disabled or require reauthentication.",
			EvidenceState: EvidenceConfirmed,
			Evidence:      mergeEvidence(withCount(examples, "count", inactive), map[string]string{"statuses": sortedStatuses(statuses)}),
			Action:        "Review and repair the affected credentials.", Destination: DestinationCredentials,
		})
	}
	if cooling > 0 {
		a.add(Diagnostic{
			Code: "credentials_cooling", Severity: SeverityWarning, Component: ComponentCredentials,
			Title: "Credentials are cooling down", Message: "Some credentials are temporarily cooling down after an upstream rate limit or quota response.",
			EvidenceState: EvidenceObserved, Evidence: withCount(examples, "count", cooling),
			Action: "Wait for the cooldown to expire or review the affected provider in Provider Health.", Destination: DestinationCredentials,
		})
	}
	if missingSecret+expired+inactive+cooling == 0 {
		a.add(Diagnostic{
			Code: "credentials_healthy", Severity: SeverityHealthy, Component: ComponentCredentials,
			Title: "Credential evidence is healthy", Message: "The visible credential registry reports no missing secrets, expired credentials or active credential cooldowns.",
			EvidenceState: EvidenceConfirmed,
			Destination:   DestinationCredentials,
		})
	}
}

func (a *analyzer) routingPolicy() {
	mode := textValue(a.in.Routing.DispatchMode)
	evidence := map[string]string{"dispatchMode": mode, "strategy": textValue(a.in.Routing.Strategy), "onlyFree": boolText(a.in.Routing.OnlyFree)}
	switch a.in.Routing.DispatchMode {
	case "shadow":
		a.add(Diagnostic{
			Code: "routing_dispatch_shadow", Severity: SeverityInformation, Component: ComponentRouting,
			Title: "Dispatch mode is shadow only", Message: "RouteNest builds the unified plan for comparison, but live delivery still uses the legacy selection path. A candidate shown here may not be the provider that serves the next request.",
			EvidenceState: EvidenceConfirmed, Evidence: evidence,
			Action: "Switch to enforce mode only after validating the planner against real traffic.", Destination: DestinationRouting, Subpage: "inspect",
		})
	case "legacy":
		a.add(Diagnostic{
			Code: "routing_dispatch_legacy", Severity: SeverityInformation, Component: ComponentRouting,
			Title: "Dispatch mode is legacy", Message: "Live delivery uses the legacy selection path. Unified planner results explain configuration but do not control the next request.",
			EvidenceState: EvidenceConfirmed, Evidence: evidence,
			Action: "Validate and switch to enforce mode if unified planning should control delivery.", Destination: DestinationRouting, Subpage: "inspect",
		})
	}
	if a.in.Routing.OnlyFree {
		a.add(Diagnostic{
			Code: "routing_only_free_enabled", Severity: SeverityInformation, Component: ComponentRouting,
			Title: "Free-only routing is enabled", Message: "Routes whose access class is not verified free are excluded from selection.",
			EvidenceState: EvidenceConfirmed, Evidence: evidence,
			Action: "Review model access classes or the provider's Free-only policy if paid routes should be eligible.", Destination: DestinationRouting, Subpage: "inspect",
		})
	}
	if a.in.Routing.SessionAffinity {
		a.add(Diagnostic{
			Code: "routing_session_affinity_limited", Severity: SeverityInformation, Component: ComponentRouting,
			Title: "Session affinity is not applied to previews", Message: "Session affinity is configured, but configuration previews and diagnostics do not apply a conversation's affinity binding. Real traffic can select a different provider for an existing conversation.",
			EvidenceState: EvidenceConfirmed, Evidence: evidence,
			Action: "Use request logs or live traffic to confirm conversation affinity.", Destination: DestinationRouting, Subpage: "inspect",
		})
	}
}

type observationGroup struct {
	count     int
	providers map[string]bool
	models    map[string]bool
	until     time.Time
}

func (a *analyzer) availability() {
	if a.in.ObservationsErr != nil {
		a.add(Diagnostic{
			Code: "routing_availability_unavailable", Severity: SeverityUnknown, Component: ComponentRouting,
			Title: "Availability evidence is unavailable", Message: "The authoritative availability store could not be read. RouteNest cannot confirm whether cooldowns or upstream failures are currently suppressing routes.",
			EvidenceState: EvidenceUnknown,
			Action:        "Review runtime-state storage and retry diagnostics.", Destination: DestinationProviders,
		})
		return
	}
	if len(a.in.Observations) == 0 {
		a.add(Diagnostic{
			Code: "routing_availability_evidence_missing", Severity: SeverityInformation, Component: ComponentRouting,
			Title: "No availability evidence is recorded", Message: "No active cooldown or failure observation exists. Missing observations are not proof that every provider is healthy.",
			EvidenceState: EvidenceUnknown,
			Action:        "Send a request or test a provider connection before treating routing health as verified.", Destination: DestinationProviders,
		})
	}
	groups := map[string]*observationGroup{}
	addGroup := func(code string, observation domain.AvailabilityObservation) {
		group := groups[code]
		if group == nil {
			group = &observationGroup{providers: map[string]bool{}, models: map[string]bool{}}
			groups[code] = group
		}
		group.count++
		if observation.Scope.ProviderID != "" {
			group.providers[string(observation.Scope.ProviderID)] = true
		}
		if observation.Scope.ModelID != "" {
			group.models[observation.Scope.ModelID] = true
		}
		group.until = earlier(group.until, observation.Until)
	}
	for _, observation := range a.in.Observations {
		if !providerstate.Active(observation, a.now) {
			continue
		}
		switch observation.Kind {
		case domain.ObservationRateLimited:
			switch {
			case observation.Scope.CredentialID != "":
				addGroup("routing_credential_cooldown", observation)
			case observation.Scope.ModelID != "":
				addGroup("routing_model_cooldown", observation)
			default:
				addGroup("routing_provider_cooldown", observation)
			}
		case domain.ObservationQuotaExhausted:
			addGroup("routing_upstream_quota_exhausted", observation)
		case domain.ObservationAuthExpired:
			addGroup("routing_auth_expired", observation)
		case domain.ObservationModelGone:
			addGroup("routing_model_gone", observation)
		case domain.ObservationTransientFailure:
			addGroup("routing_transient_failures", observation)
		}
	}
	state := EvidenceObserved
	if a.in.Runtime.Stale || a.in.Runtime.Degraded || !a.in.Runtime.Ready {
		state = EvidenceStale
	}
	for _, code := range sortedGroupCodes(groups) {
		group := groups[code]
		evidence := map[string]string{"count": intText(group.count)}
		examples := map[string]string{
			"providers": listText(sortedSet(group.providers)),
			"models":    listText(sortedSet(group.models)),
		}
		if until := group.until; !until.IsZero() {
			examples["until"] = until.UTC().Format(time.RFC3339)
		}
		severity := SeverityWarning
		title, message, action := "", "", ""
		switch code {
		case "routing_provider_cooldown":
			title = "Provider cooldowns are active"
			message = "One or more providers are temporarily excluded after an upstream rate-limit or availability response."
			action = "Wait for the cooldown to expire, inspect Provider Health, or select another provider."
		case "routing_model_cooldown":
			title = "Model cooldowns are active"
			message = "One or more provider-scoped models are temporarily excluded after an upstream rate-limit or availability response."
			action = "Wait for the cooldown to expire or review the model's providers."
		case "routing_credential_cooldown":
			title = "Credential cooldowns are active"
			message = "One or more credentials are temporarily excluded after an upstream rate-limit or availability response. Credential identities are not included."
			action = "Wait for the cooldown to expire or review credential status with permission."
		case "routing_upstream_quota_exhausted":
			title = "Upstream quota exhaustion is recorded"
			message = "Upstream quota or allowance evidence is currently suppressing one or more routes. This is separate from RouteNest's configured token budget."
			action = "Review Usage and Quotas and wait for the reported reset evidence."
		case "routing_auth_expired":
			title = "Upstream authentication has expired"
			message = "One or more routes are suppressed because the upstream reported expired authentication."
			action = "Reauthenticate the affected credentials, then retry."
		case "routing_model_gone":
			title = "An upstream model was reported gone"
			message = "One or more provider-scoped model routes are suppressed because the upstream reported that the model is unavailable."
			action = "Refresh the provider's models or remove the affected offering."
		case "routing_transient_failures":
			severity = SeverityInformation
			title = "Transient upstream failures are recorded"
			message = "One or more routes have recent transient-failure evidence. The gateway retries according to normal routing policy."
			action = "Review request logs if failures continue."
		}
		evidence = mergeEvidence(evidence, examples)
		destination := DestinationProviders
		if code == "routing_upstream_quota_exhausted" {
			destination = DestinationQuota
		}
		a.add(Diagnostic{
			Code: code, Severity: severity, Component: ComponentRouting,
			Title: title, Message: message, EvidenceState: state, Evidence: evidence,
			Action: action, Destination: destination,
		})
	}
}

func (a *analyzer) budget() {
	if !a.in.BudgetAvailable {
		return
	}
	if len(a.in.BudgetExhausted) == 0 {
		return
	}
	providers := map[string]bool{}
	models := map[string]bool{}
	for _, key := range a.in.BudgetExhausted {
		providers[string(key.ProviderID)] = true
		models[key.ModelID] = true
	}
	state := EvidenceConfirmed
	if a.in.Runtime.Stale || a.in.Runtime.Degraded || !a.in.Runtime.Ready {
		state = EvidenceStale
	}
	a.add(Diagnostic{
		Code: "routing_budget_exhausted", Severity: SeverityWarning, Component: ComponentRouting,
		Title: "Configured provider budgets are exhausted", Message: "One or more provider/model offerings have reached a configured RPM, daily-request or token budget and are excluded from routing until the window resets.",
		EvidenceState: state,
		Evidence: map[string]string{
			"count":     intText(len(a.in.BudgetExhausted)),
			"providers": listText(sortedSet(providers)),
			"models":    listText(sortedSet(models)),
		},
		Action: "Review Usage and Quotas or wait for the affected window to reset.", Destination: DestinationQuota,
	})
}

func (a *analyzer) preview() {
	model := cleanText(a.in.Model)
	if model == "" {
		return
	}
	if a.in.PreviewErrCode != "" {
		code, severity, title, message, action, state := "routing_preview_failed", SeverityUnknown,
			"Route preview could not be completed", "The server could not build an authoritative routing plan for the selected model. This is not evidence that the model is healthy or unhealthy.",
			"Retry diagnostics or check the server logs.", EvidenceUnknown
		switch a.in.PreviewErrCode {
		case routing.PreviewStateUnavailable:
			code, severity, title = "routing_preview_state_unavailable", SeverityCritical, "Routing preview state is unavailable"
			message = "The authoritative routing snapshot could not be built, so no candidate list can be trusted."
			action = "Review runtime-state storage and provider configuration, then retry."
		case routing.PreviewInvalidModel:
			code, severity, title, state = "routing_model_invalid", SeverityWarning, "Selected model reference is invalid", EvidenceConfirmed
			message = "The selected model reference is not valid. Enter a logical model ID, alias or combo ID."
			action = "Correct the model reference and run diagnostics again."
		case routing.PreviewModelRejected:
			code, severity, title, state = "routing_model_rejected", SeverityWarning, "Selected model is rejected", EvidenceConfirmed
			message = "The selected model is rejected by the client-model safety rules before planning."
			action = "Review the configured model exclusions and aliases."
		case routing.PreviewModelDisabled:
			code, severity, title, state = "routing_model_disabled", SeverityWarning, "Selected model is disabled", EvidenceConfirmed
			message = "The selected model is disabled, so it cannot be selected for routing."
			action = "Enable the model on the Models page if it should be routable."
		case routing.PreviewComboDisabled:
			code, severity, title, state = "routing_combo_disabled", SeverityWarning, "Selected combo is disabled", EvidenceConfirmed
			message = "The selected model combo is disabled, so it cannot be selected for routing."
			action = "Enable the combo or choose another model."
		case routing.PreviewProviderPinInvalid, routing.PreviewProviderPinAmbig, routing.PreviewProviderPinConflict, routing.PreviewProviderPinCombo:
			code, severity, title, state = "routing_model_pin_invalid", SeverityWarning, "Selected model pin is invalid", EvidenceConfirmed
			message = "The selected model reference contains a provider pin that is not valid for the current configuration."
			action = "Remove or correct the provider pin in the model reference."
		}
		a.add(Diagnostic{
			Code: code, Severity: severity, Component: ComponentRouting,
			Title: title, Message: message, EvidenceState: state,
			Evidence: map[string]string{"model": model},
			Action:   action, Destination: DestinationRouting, Subpage: "inspect",
		})
		return
	}
	preview := a.in.Preview
	if preview == nil {
		a.add(Diagnostic{
			Code: "routing_preview_failed", Severity: SeverityUnknown, Component: ComponentRouting,
			Title: "Route preview could not be completed", Message: "The server returned no routing preview for the selected model.",
			EvidenceState: EvidenceUnknown, Evidence: map[string]string{"model": model},
			Action: "Retry diagnostics or check the server logs.", Destination: DestinationRouting, Subpage: "inspect",
		})
		return
	}

	evidence := map[string]string{
		"model":         cleanText(preview.ResolvedModel),
		"requested":     cleanText(preview.RequestedModel),
		"clientModel":   cleanText(preview.ClientModel),
		"mode":          textValue(preview.Policy.Mode),
		"candidates":    intText(len(preview.Candidates)),
		"excluded":      intText(len(preview.Excluded)),
		"observations":  intText(len(preview.Evidence.Observations)),
		"budgetBlocked": intText(len(preview.Evidence.BudgetExhausted)),
	}
	if len(preview.Candidates) == 0 {
		a.add(Diagnostic{
			Code: "routing_no_eligible_candidate", Severity: SeverityCritical, Component: ComponentRouting,
			Title: "No eligible candidate for the selected model", Message: "The server-authoritative planner produced no routable candidate for this model under the current policy and state.",
			EvidenceState: EvidenceConfirmed, Evidence: evidence,
			Action: "Review the exclusion reasons, then check providers, models, credentials, cooldowns and budgets.", Destination: DestinationRouting, Subpage: "inspect",
		})
	} else {
		selected := preview.Candidates[0]
		evidence["selectedProvider"] = textValue(selected.ProviderID)
		evidence["selectedProviderName"] = cleanText(selected.ProviderName)
		evidence["selectedModel"] = cleanText(selected.ModelID)
		evidence["selectedAccess"] = textValue(selected.Access)
		a.add(Diagnostic{
			Code: "routing_candidate_available", Severity: SeverityHealthy, Component: ComponentRouting,
			Title: "A routing candidate is available", Message: "The server-authoritative planner found at least one eligible candidate for the selected model.",
			EvidenceState: EvidenceConfirmed, Evidence: evidence,
			Action: "Review ordered candidates and exclusions in the Live Routing Preview.", Destination: DestinationRouting, Subpage: "inspect",
		})
	}

	if preview.Policy.Pinned {
		a.add(Diagnostic{
			Code: "routing_route_pinned", Severity: SeverityInformation, Component: ComponentRouting,
			Title: "The selected route is provider-pinned", Message: "The model reference restricts routing to one provider, so other providers cannot be used as fallback.",
			EvidenceState: EvidenceConfirmed,
			Evidence:      map[string]string{"model": cleanText(preview.ResolvedModel), "provider": textValue(preview.Policy.Pin)},
			Action:        "Remove the provider pin if automatic fallback should be available.", Destination: DestinationRouting, Subpage: "inspect",
		})
	}

	a.previewExclusions(preview)
}

func (a *analyzer) previewExclusions(preview *routing.PreviewResult) {
	if len(preview.Excluded) == 0 {
		return
	}
	type exclusionGroup struct {
		code      string
		reasons   map[string]bool
		providers map[string]bool
		models    map[string]bool
	}
	groups := map[string]*exclusionGroup{}
	groupFor := func(key, code, reason, provider, model string) {
		group := groups[key]
		if group == nil {
			group = &exclusionGroup{code: code, reasons: map[string]bool{}, providers: map[string]bool{}, models: map[string]bool{}}
			groups[key] = group
		}
		if reason != "" {
			group.reasons[reason] = true
		}
		if provider != "" {
			group.providers[provider] = true
		}
		if model != "" {
			group.models[model] = true
		}
	}
	for _, excluded := range preview.Excluded {
		switch excluded.Reason {
		case string(routing.ExclusionNotFreeEligible):
			groupFor("free", "routing_route_free_only_exclusion", excluded.Reason, excluded.ProviderID, excluded.ModelID)
		case string(routing.ExclusionProviderCooldown), string(routing.ExclusionModelCooldown), string(routing.ExclusionCredentialCooldown), string(routing.ExclusionEgressCooldown):
			groupFor("cooldown", "routing_route_cooldown", excluded.Reason, excluded.ProviderID, excluded.ModelID)
		case string(routing.ExclusionBudgetExhausted):
			groupFor("budget", "routing_route_budget_exhausted", excluded.Reason, excluded.ProviderID, excluded.ModelID)
		case string(routing.ExclusionCredentialMissing), string(routing.ExclusionCredentialExpired), string(routing.ExclusionAuthExpired):
			groupFor("credential", "routing_route_credential_unavailable", excluded.Reason, excluded.ProviderID, excluded.ModelID)
		case string(routing.ExclusionModelGone):
			groupFor("gone", "routing_route_model_gone", excluded.Reason, excluded.ProviderID, excluded.ModelID)
		default:
			groupFor("offering", "routing_route_offering_unavailable", excluded.Reason, excluded.ProviderID, excluded.ModelID)
		}
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		group := groups[key]
		count := 0
		for _, excluded := range preview.Excluded {
			if matchesExclusionGroup(key, excluded) {
				count++
			}
		}
		severity := SeverityWarning
		title, message, action := "", "", ""
		switch group.code {
		case "routing_route_free_only_exclusion":
			title = "Free-only policy excludes routes"
			message = "One or more candidates were refused because their access class is not verified free."
			action = "Review model access classes or the provider's Free-only policy."
		case "routing_route_cooldown":
			title = "Cooldowns exclude routes"
			message = "One or more candidates were refused because a provider, model, credential or egress endpoint is cooling down."
			action = "Wait for cooldowns to expire or review Provider Health."
		case "routing_route_budget_exhausted":
			title = "Budgets exclude routes"
			message = "One or more candidates were refused because a configured provider budget is exhausted."
			action = "Review Usage and Quotas or wait for the budget window to reset."
		case "routing_route_credential_unavailable":
			title = "Credentials exclude routes"
			message = "One or more candidates were refused because no eligible credential was available. Credential identities are not included."
			action = "Review credential status and cooldowns with permission."
		case "routing_route_model_gone":
			title = "Gone upstream models exclude routes"
			message = "One or more candidates were refused because the upstream model is marked gone."
			action = "Refresh models or remove the affected offering."
		default:
			severity = SeverityInformation
			title = "Offering restrictions exclude routes"
			message = "One or more candidates were refused because the provider or offering is disabled, delisted, inactive or not selectable."
			action = "Review provider and model state if these candidates should be routable."
		}
		a.add(Diagnostic{
			Code: group.code, Severity: severity, Component: ComponentRouting,
			Title: title, Message: message, EvidenceState: EvidenceConfirmed,
			Evidence: map[string]string{
				"count":     intText(count),
				"reasons":   listText(sortedSet(group.reasons)),
				"providers": listText(sortedSet(group.providers)),
				"models":    listText(sortedSet(group.models)),
			},
			Action: action, Destination: DestinationRouting, Subpage: "inspect",
		})
	}
}

func matchesExclusionGroup(key string, excluded routing.PreviewExclusion) bool {
	switch key {
	case "free":
		return excluded.Reason == string(routing.ExclusionNotFreeEligible)
	case "cooldown":
		switch excluded.Reason {
		case string(routing.ExclusionProviderCooldown), string(routing.ExclusionModelCooldown), string(routing.ExclusionCredentialCooldown), string(routing.ExclusionEgressCooldown):
			return true
		}
	case "budget":
		return excluded.Reason == string(routing.ExclusionBudgetExhausted)
	case "credential":
		switch excluded.Reason {
		case string(routing.ExclusionCredentialMissing), string(routing.ExclusionCredentialExpired), string(routing.ExclusionAuthExpired):
			return true
		}
	case "gone":
		return excluded.Reason == string(routing.ExclusionModelGone)
	default:
		switch excluded.Reason {
		case string(routing.ExclusionProviderDisabled), string(routing.ExclusionProviderNotPinned), string(routing.ExclusionOfferingDisabled),
			string(routing.ExclusionOfferingDelisted), string(routing.ExclusionOfferingInactive), string(routing.ExclusionNegativeWeight):
			return true
		}
	}
	return false
}

func (a *analyzer) requestLogs() {
	if a.in.RequestLogsErr != nil {
		a.add(Diagnostic{
			Code: "request_logs_unavailable", Severity: SeverityUnknown, Component: ComponentLogs,
			Title: "Request-log evidence is unavailable", Message: "The in-memory request-log snapshot could not be read, so recent failure history cannot be assessed.",
			EvidenceState: EvidenceUnknown,
			Action:        "Review server logs and retry diagnostics.", Destination: DestinationLogs,
		})
		return
	}
	model := cleanText(a.in.Model)
	logs := append([]domain.RequestLog(nil), a.in.RequestLogs...)
	sort.SliceStable(logs, func(i, j int) bool {
		if !logs[i].StartedAt.Equal(logs[j].StartedAt) {
			return logs[i].StartedAt.After(logs[j].StartedAt)
		}
		return logs[i].ID > logs[j].ID
	})
	if len(logs) == 0 {
		a.add(Diagnostic{
			Code: "request_logs_empty", Severity: SeverityInformation, Component: ComponentLogs,
			Title: "No request-log evidence is available", Message: "No stored request logs are available. This does not prove the gateway is healthy; route failures may simply not have been recorded yet.",
			EvidenceState: EvidenceUnknown,
			Action:        "Send a request or review provider connectivity before treating the gateway as verified healthy.", Destination: DestinationLogs,
		})
		return
	}
	if model != "" {
		filtered := make([]domain.RequestLog, 0, len(logs))
		for _, entry := range logs {
			if entry.Model == model || entry.RequestedModel == model {
				filtered = append(filtered, entry)
			}
		}
		if len(filtered) == 0 {
			a.add(Diagnostic{
				Code: "request_logs_no_model_samples", Severity: SeverityInformation, Component: ComponentLogs,
				Title: "No request-log samples for the selected model", Message: "Stored request logs exist, but none match the selected model or combo ID. Recent traffic cannot confirm or refute this route.",
				EvidenceState: EvidenceUnknown, Evidence: map[string]string{"model": model},
				Action: "Choose a model that has handled traffic or review all request logs.", Destination: DestinationLogs,
			})
			return
		}
		logs = filtered
	}
	if len(logs) > requestLogSampleSize {
		logs = logs[:requestLogSampleSize]
	}
	failures, cancelled, consecutive := 0, 0, 0
	var latestFailure time.Time
	var latestStatus int
	var latestOutcome domain.SemanticOutcome
	for index, entry := range logs {
		if entry.SemanticOutcome == domain.SemanticCancelled {
			cancelled++
		}
		if requestFailed(entry) {
			failures++
			if latestFailure.IsZero() {
				latestFailure = entry.StartedAt
			}
			if index == consecutive {
				consecutive++
			}
		}
	}
	latest := logs[0]
	if len(latest.Attempts) > 0 {
		latestStatus = latest.Attempts[len(latest.Attempts)-1].Status
	}
	latestOutcome = latest.SemanticOutcome
	evidence := map[string]string{
		"sampleSize":          intText(len(logs)),
		"failures":            intText(failures),
		"cancelled":           intText(cancelled),
		"consecutiveFailures": intText(consecutive),
		"latestAt":            latest.StartedAt.UTC().Format(time.RFC3339),
	}
	if !latestFailure.IsZero() {
		evidence["lastFailureAt"] = latestFailure.UTC().Format(time.RFC3339)
	}
	if latestStatus != 0 {
		evidence["latestStatus"] = intText(latestStatus)
	}
	if latestOutcome != "" {
		evidence["latestOutcome"] = string(latestOutcome)
	}
	if model != "" {
		evidence["model"] = model
	}
	if requestFailed(latest) {
		a.add(Diagnostic{
			Code: "request_logs_recent_failure", Severity: SeverityWarning, Component: ComponentLogs,
			Title: "The most recent request failed", Message: "The newest sampled request did not complete successfully. The recorded failure may be retryable or require configuration changes.",
			EvidenceState: EvidenceObserved, Evidence: evidence,
			Action: "Open Request Logs to inspect the recorded failure without exposing prompts, responses or raw credentials.", Destination: DestinationLogs,
		})
		return
	}
	if failures > 0 {
		a.add(Diagnostic{
			Code: "request_logs_failure_history", Severity: SeverityInformation, Component: ComponentLogs,
			Title: "Earlier sampled requests failed", Message: "The newest sampled request succeeded, but failures remain in the recent request-log sample.",
			EvidenceState: EvidenceObserved, Evidence: evidence,
			Action: "Review Request Logs if the failure pattern continues.", Destination: DestinationLogs,
		})
		return
	}
	a.add(Diagnostic{
		Code: "request_logs_recent_success", Severity: SeverityHealthy, Component: ComponentLogs,
		Title: "Recent sampled requests succeeded", Message: "The recent request-log sample contains no failed requests. This is observed evidence, not a guarantee for the next request.",
		EvidenceState: EvidenceObserved, Evidence: evidence,
		Destination: DestinationLogs,
	})
}

func (a *analyzer) finish() Result {
	sort.SliceStable(a.diags, func(i, j int) bool {
		left, right := severityRank(a.diags[i].Severity), severityRank(a.diags[j].Severity)
		if left != right {
			return left < right
		}
		if a.diags[i].Component != a.diags[j].Component {
			return a.diags[i].Component < a.diags[j].Component
		}
		return a.diags[i].Code < a.diags[j].Code
	})
	if len(a.diags) > maxDiagnostics {
		a.truncated = len(a.diags) - (maxDiagnostics - 1)
		a.diags = a.diags[:maxDiagnostics-1]
		a.diags = append(a.diags, Diagnostic{
			Code: "diagnostics_truncated", Severity: SeverityInformation, Component: ComponentGateway,
			Title: "Diagnostics output was truncated", Message: "More diagnostic signals were found than the bounded response can show. Remaining signals were omitted to keep the response bounded.",
			EvidenceState: EvidenceUnknown, Evidence: map[string]string{"omitted": intText(a.truncated)},
			Action: "Narrow the model selection or resolve the highest-severity issues, then run diagnostics again.", Destination: DestinationHealth,
		})
		sort.SliceStable(a.diags, func(i, j int) bool {
			left, right := severityRank(a.diags[i].Severity), severityRank(a.diags[j].Severity)
			if left != right {
				return left < right
			}
			return a.diags[i].Code < a.diags[j].Code
		})
	}

	result := Result{
		SnapshotAt:      a.now.UTC(),
		Model:           cleanText(a.in.Model),
		OverallSeverity: SeverityHealthy,
		Diagnostics:     a.diags,
		Coverage:        a.coverage(),
	}
	// Information-only findings do not turn an otherwise working gateway into a
	// degraded one; they remain listed and counted separately.
	result.OverallSeverity = SeverityHealthy
	if len(a.diags) == 0 {
		result.OverallSeverity = SeverityUnknown
	}
	for _, diagnostic := range a.diags {
		switch diagnostic.Severity {
		case SeverityCritical, SeverityWarning, SeverityUnknown:
			result.OverallSeverity = diagnostic.Severity
		}
		if result.OverallSeverity != SeverityHealthy {
			break
		}
	}
	for _, diagnostic := range a.diags {
		switch diagnostic.Severity {
		case SeverityCritical:
			result.Counts.Critical++
		case SeverityWarning:
			result.Counts.Warning++
		case SeverityUnknown:
			result.Counts.Unknown++
		case SeverityInformation:
			result.Counts.Information++
		case SeverityHealthy:
			result.Counts.Healthy++
		}
	}
	result.Limitations = a.limitations(result.Coverage)
	if result.Diagnostics == nil {
		result.Diagnostics = []Diagnostic{}
	}
	if result.Limitations == nil {
		result.Limitations = []string{}
	}
	return result
}

func (a *analyzer) coverage() Coverage {
	coverage := Coverage{
		ClientAuthentication: "unavailable", Providers: "unavailable", Offerings: "unavailable",
		Credentials: "hidden", Availability: "unavailable", Budget: "not_configured",
		RequestLogs: "unavailable", RoutingPreview: "not_requested",
	}
	if a.in.ClientAuthErr == nil {
		if a.in.ClientAuthCount == 0 {
			coverage.ClientAuthentication = "open"
		} else {
			coverage.ClientAuthentication = "configured"
		}
	}
	if a.in.InstancesErr == nil {
		coverage.Providers = "ready"
	}
	if a.in.OfferingsErr == nil {
		coverage.Offerings = "ready"
	}
	if a.in.CredentialsIncluded {
		if a.in.CredentialsErr == nil {
			coverage.Credentials = "visible"
		} else {
			coverage.Credentials = "unavailable"
		}
	}
	if a.in.ObservationsErr == nil {
		coverage.Availability = "ready"
	}
	if a.in.BudgetAvailable {
		coverage.Budget = "ready"
	}
	if a.in.RequestLogsErr != nil {
		coverage.RequestLogs = "unavailable"
	} else if len(a.in.RequestLogs) == 0 {
		coverage.RequestLogs = "empty"
	} else {
		coverage.RequestLogs = "sampled"
	}
	if cleanText(a.in.Model) != "" {
		if a.in.PreviewErrCode != "" || a.in.Preview == nil {
			coverage.RoutingPreview = "unavailable"
		} else {
			coverage.RoutingPreview = "ready"
		}
	}
	return coverage
}

func (a *analyzer) limitations(coverage Coverage) []string {
	out := []string{"read_only", "no_upstream_probe", "not_a_guarantee", "conditions_may_change"}
	if cleanText(a.in.Model) == "" {
		out = append(out, "routing_model_not_selected")
	}
	if coverage.Credentials == "hidden" {
		out = append(out, "credentials_restricted")
	}
	if coverage.Availability == "ready" && len(a.in.Observations) == 0 {
		out = append(out, "availability_evidence_missing")
	}
	if coverage.RequestLogs == "empty" {
		out = append(out, "request_log_evidence_empty")
	} else if coverage.RequestLogs == "sampled" && len(a.in.RequestLogs) > requestLogSampleSize {
		out = append(out, "request_log_sample_bounded")
	}
	if coverage.RoutingPreview == "unavailable" {
		out = append(out, "routing_preview_unavailable")
	}
	if a.truncated > 0 {
		out = append(out, "diagnostics_bounded")
	}
	return out
}

func severityRank(severity Severity) int {
	switch severity {
	case SeverityCritical:
		return 0
	case SeverityWarning:
		return 1
	case SeverityUnknown:
		return 2
	case SeverityInformation:
		return 3
	case SeverityHealthy:
		return 4
	default:
		return 5
	}
}

func credentialExpired(credential domain.ProviderCredential, now time.Time) bool {
	if credential.Status == "expired" {
		return true
	}
	return !credential.ExpiresAt.IsZero() && !now.Before(credential.ExpiresAt) && !credential.Refreshable
}

func credentialCoolingUntil(credential domain.ProviderCredential, now time.Time) (time.Time, bool) {
	var earliest time.Time
	if now.Before(credential.CooldownUntil) {
		earliest = credential.CooldownUntil
	}
	for _, until := range credential.ModelCooldowns {
		if now.Before(until) {
			earliest = earlier(earliest, until)
		}
	}
	return earliest, !earliest.IsZero()
}

func addCredentialProviders(providers map[string]bool, credential domain.ProviderCredential) {
	for _, providerID := range credential.ProviderIDs {
		if providerID != "" {
			providers[string(providerID)] = true
		}
	}
}

func requestFailed(entry domain.RequestLog) bool {
	if entry.SemanticOutcome == domain.SemanticCancelled {
		return false
	}
	return !entry.Completed || entry.Error != "" || entry.SemanticOutcome == domain.SemanticRetryable || entry.SemanticOutcome == domain.SemanticNonRetryable
}

func earlier(current, candidate time.Time) time.Time {
	if candidate.IsZero() {
		return current
	}
	if current.IsZero() || candidate.Before(current) {
		return candidate
	}
	return current
}

func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func intText(value int) string {
	return fmt.Sprintf("%d", value)
}

func withCount(evidence map[string]string, key string, count int) map[string]string {
	out := make(map[string]string, len(evidence)+1)
	for k, v := range evidence {
		out[k] = v
	}
	out[key] = intText(count)
	return out
}

func mergeEvidence(left, right map[string]string) map[string]string {
	out := make(map[string]string, len(left)+len(right))
	for k, v := range left {
		out[k] = v
	}
	for k, v := range right {
		out[k] = v
	}
	return out
}

func sanitizeEvidence(evidence map[string]string) map[string]string {
	if len(evidence) == 0 {
		return nil
	}
	out := make(map[string]string, len(evidence))
	for key, value := range evidence {
		out[cleanKey(key)] = textValue(value)
	}
	return out
}

func cleanKey(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "value"
	}
	var builder strings.Builder
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			builder.WriteRune(r)
		}
		if builder.Len() >= 32 {
			break
		}
	}
	if builder.Len() == 0 {
		return "value"
	}
	return builder.String()
}

func textValue(value string) string {
	value = cleanText(value)
	if len(value) > evidenceValueLimit {
		value = value[:evidenceValueLimit]
	}
	return value
}

// cleanText removes control characters and trims whitespace. It is used for
// provider/model identifiers and names copied into evidence.
func cleanText(value string) string {
	value = strings.TrimSpace(value)
	var builder strings.Builder
	for _, r := range value {
		if unicode.IsControl(r) {
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

func listText(values []string) string {
	if len(values) == 0 {
		return ""
	}
	limit := len(values)
	if limit > evidenceExampleLimit {
		limit = evidenceExampleLimit
	}
	out := strings.Join(values[:limit], ", ")
	if len(values) > limit {
		out += fmt.Sprintf(" +%d", len(values)-limit)
	}
	return textValue(out)
}

func sortedSet(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		if value != "" {
			out = append(out, textValue(value))
		}
	}
	sort.Strings(out)
	return out
}

func providerIDStrings(values map[string]bool) []string {
	return sortedSet(values)
}

func sortedStatuses(statuses map[string]int) string {
	keys := make([]string, 0, len(statuses))
	for key := range statuses {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", key, statuses[key]))
	}
	return strings.Join(parts, ", ")
}

func sortedGroupCodes(groups map[string]*observationGroup) []string {
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
