package domain

import "time"

// Provider credential modes. A provider instance declares which one it uses so
// an API key and a bound login connection are never mixed silently.
const (
	ProviderAuthTypeAPIKey = "api_key"
	ProviderAuthTypeOAuth  = "oauth"
)

// CustomProvider is a user-configured OpenAI-compatible upstream.
type CustomProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// FamilyID explicitly places this configured instance in one immutable
	// provider family. Empty on legacy records until family migration assigns it.
	FamilyID ProviderFamilyID `json:"familyId,omitempty"`
	BaseURL  string           `json:"baseURL"`
	APIKey   string           `json:"apiKey"`
	// AuthType is the explicit credential mode ("api_key" or "oauth"). Empty on
	// legacy records; the provider layer infers it once and persists on save.
	AuthType string `json:"authType,omitempty"`
	// DefinitionID is the built-in preset ID this instance was created from. It
	// keeps adapter, protocol and catalogue behavior stable when BaseURL drifts.
	DefinitionID string `json:"definitionId,omitempty"`
	// APIProtocol selects the upstream wire protocol when this provider was
	// configured manually: "" or "openai-chat" (default), "openai-responses",
	// "anthropic" or "gemini". A definition that mandates its own protocol
	// (for example qoder) keeps precedence.
	APIProtocol string            `json:"apiProtocol,omitempty"`
	ModelIDs    []string          `json:"modelIds"`
	Headers     map[string]string `json:"headers,omitempty"`
	Enabled     bool              `json:"enabled"`
	Priority    int               `json:"priority"`
	TimeoutSec  int               `json:"timeoutSec,omitempty"`
	ModelMap    map[string]string `json:"modelMap,omitempty"`
	// ProxyURL overrides the egress for this provider: empty inherits the
	// global transport, "direct"/"none" bypasses every proxy, and any other
	// value must be a supported proxy URL.
	ProxyURL string `json:"proxyUrl,omitempty"`
	// Weight is used by the weighted_round_robin strategy. 0 means 1;
	// negative values exclude the provider from that strategy.
	Weight int `json:"weight,omitempty"`
	// Free is a provider-level flag used for statistics and fallback hints.
	// It is not a per-model access entitlement.
	Free bool `json:"free"`
	// AccessPolicy is the administrator's explicit Free-only setting for this
	// provider: "detect" (also the empty value), "all_free" or "allow_all". Unlike
	// Free it does change routing, so only an administrator may set it: presets,
	// syncs and imports never do.
	AccessPolicy ProviderAccessPolicy `json:"accessPolicy,omitempty"`
	// ConnectionID binds one logged-in provider connection.
	ConnectionID string `json:"connectionId,omitempty"`
	// ConnectionIDs pools several connections for round-robin and failover.
	ConnectionIDs []string `json:"connectionIds,omitempty"`
	RpmLimit      int      `json:"rpmLimit,omitempty"`
	DailyLimit    int      `json:"dailyRequestLimit,omitempty"`
	// TokenLimit token 预算（如 10000000 = 1000 万免费额度 token），0 = 不启用。
	TokenLimit int64 `json:"tokenLimit,omitempty"`
	// TokenWindow 配额窗口："monthly"（默认，空值视同 monthly）或 "daily"。
	// 多数上游按日限额，少数按月发放免费 token 池，故窗口随 provider 配置。
	TokenWindow string    `json:"tokenWindow,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

// ProviderInstance is a redacted runtime projection of one routable upstream.
// Secrets, credential references and raw proxy URLs are deliberately excluded.
// Existing persistence continues to use CustomProvider during migration.
type ProviderInstance struct {
	ID             ProviderInstanceID         `json:"id"`
	FamilyID       ProviderFamilyID           `json:"familyId,omitempty"`
	FamilyPrefix   string                     `json:"familyPrefix,omitempty"`
	DefinitionID   ProviderDefinitionID       `json:"definitionId,omitempty"`
	AdapterID      string                     `json:"adapter"`
	Name           string                     `json:"name"`
	BaseURL        string                     `json:"baseURL"`
	Enabled        bool                       `json:"enabled"`
	RuntimeBuiltin bool                       `json:"runtimeBuiltin"`
	Deletable      bool                       `json:"deletable"`
	FreeTier       bool                       `json:"freeTier"`
	Kind           string                     `json:"kind,omitempty"`
	Priority       int                        `json:"priority,omitempty"`
	Weight         int                        `json:"weight,omitempty"`
	TimeoutSec     int                        `json:"timeoutSec,omitempty"`
	Capabilities   map[string]CapabilityState `json:"capabilities"`
	// AccessPolicy is the provider's explicit Free-only setting. It is empty
	// for the default ("detect") and for built-in routes.
	AccessPolicy ProviderAccessPolicy `json:"accessPolicy,omitempty"`
	// Logo is a relative path to the provider's brand logo, served by the
	// admin UI when available.
	Logo string `json:"logo,omitempty"`
}
