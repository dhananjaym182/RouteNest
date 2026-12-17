package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"routenest/internal/connections"
	"routenest/internal/domain"
	"routenest/internal/egress"
	"routenest/internal/modelcatalog"
	"routenest/internal/providerreg"
	"routenest/internal/upstream/qoder"
	"routenest/internal/upstream/wire"
)

// ErrDeclaredCatalog reports a provider whose upstream exposes no usable model
// catalogue. Its preset's model IDs are declarations, not live verification.
var ErrDeclaredCatalog = errors.New("upstream exposes no model catalogue; models are declared, not verified")

// discoveryTimeout bounds one catalogue read, matching the previous probes.
const discoveryTimeout = 15 * time.Second

// errConnectionUnavailable is reported when a provider is bound to login
// connections but none is usable (expired or reauth required).
const errConnectionUnavailable = "connection unavailable (expired or reauth required)"

// DiscoveryOverrides replace stored provider fields for one probe. Empty fields
// keep the stored value. A nil Headers keeps the stored headers. A non-nil map,
// including one with empty values (which delete headers), replaces them.
type DiscoveryOverrides struct {
	BaseURL string
	APIKey  string
	Headers map[string]string
}

// DiscoverModels is the single provider model-discovery entry point. Admin
// probes, import previews and periodic rechecks all call it. It:
//
//  1. resolves the base URL, key and headers, applying overrides;
//  2. resolves credentials from a bound login connection, including the
//     organization header when the flow defines one;
//  3. selects the catalogue protocol: the signed Qoder adapter for qoder
//     providers, and the generic OpenAI-shaped path for everything else;
//  4. redacts the credentials from every error it returns.
//
// It writes no state.
func DiscoverModels(p CustomProvider, ov DiscoveryOverrides) ([]upstreamModelEntry, error) {
	if b := strings.TrimRight(strings.TrimSpace(ov.BaseURL), "/"); b != "" {
		p.BaseURL = b
	}
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if Protocol(&p) == "qoder" {
		// The Qoder adapter resolves its own connection and signature.
		entries, err := DiscoverQoderModels(&p)
		if err != nil {
			return nil, fmt.Errorf("%s", modelcatalog.Redact(err.Error(), connectionSecrets(&p)...))
		}
		return entries, nil
	}

	apiKey := p.APIKey
	if ov.APIKey != "" {
		apiKey = ov.APIKey
	}
	headers := map[string]string{}
	if ov.Headers != nil {
		for k, v := range ov.Headers {
			headers[k] = v
		}
	} else {
		for k, v := range p.Headers {
			// Stored empty values are not sent, as in recheck (no deletion).
			if v != "" {
				headers[k] = v
			}
		}
	}

	preset, hasPreset := presetForProvider(&p)
	declared := hasPreset && isDeclaredCatalogPreset(preset)
	if err := validateProviderConnections(&p); err != nil {
		return nil, fmt.Errorf("%s", err.Error())
	}
	authType := EffectiveAuthType(&p)
	var connToken string
	if authType == domain.ProviderAuthTypeOAuth {
		if len(connections.ProviderConnIDs(&p)) == 0 {
			return nil, fmt.Errorf("%s", errConnectionUnavailable)
		}
		conn := connections.PickConnectionForProvider(&p)
		if conn == nil {
			return nil, fmt.Errorf("%s", errConnectionUnavailable)
		}
		if spec, hasSpec := connections.ProviderDeviceFlows[conn.Provider]; hasSpec {
			apiKey = connections.ConnectionBearer(conn, spec)
			for key, value := range connections.ProviderRequestHeaders(conn, spec) {
				headers[key] = value
			}
			if spec.UserAgent != "" && headers["User-Agent"] == "" {
				headers["User-Agent"] = spec.UserAgent
			}
		} else {
			apiKey = conn.AccessToken
		}
		connToken = apiKey
	}

	// WorkBuddy global exposes an account-scoped CLI whitelist rather than an
	// OpenAI /models route. Ask for it before falling back to the declared
	// preset list, which is only a region-time snapshot.
	if preset, ok := presetForProvider(&p); ok && preset.ID == "workbuddy" && apiKey != "" {
		if entries, err := workBuddyAccountCatalog(p.BaseURL, apiKey, headers); err == nil && len(entries) > 0 {
			return entries, nil
		}
	}

	if declared {
		return nil, ErrDeclaredCatalog
	}

	switch Protocol(&p) {
	case wire.ProtocolAnthropic:
		return discoverAnthropicModels(p.BaseURL, apiKey, headers)
	case wire.ProtocolGemini:
		return discoverGeminiModels(p.BaseURL, apiKey, headers)
	}

	fetcherBase, fetcherType := modelcatalog.CatalogueSourceFor(p.BaseURL)
	entries, err := modelcatalog.Discover(modelcatalog.Request{
		Client:      discoveryClient(),
		BaseURL:     p.BaseURL,
		APIKey:      apiKey,
		Headers:     headers,
		FetcherBase: fetcherBase,
		FetcherType: fetcherType,
	})
	if err != nil {
		secrets := []string{apiKey, connToken}
		for _, v := range headers {
			if len(v) >= 8 {
				secrets = append(secrets, v)
			}
		}
		return nil, fmt.Errorf("%s", modelcatalog.Redact(err.Error(), secrets...))
	}
	return entries, nil
}

// presetForProvider resolves the built-in definition that owns p. The stored
// definition ID wins over the base URL.
func presetForProvider(p *CustomProvider) (providerreg.Preset, bool) {
	return DefinitionFor(providerreg.Builtin(), p)
}

// isDeclaredCatalogPreset reports a login preset with static model IDs and no
// usable catalogue endpoint. The IDs remain declarations, not live evidence.
func isDeclaredCatalogPreset(p providerreg.Preset) bool {
	return p.AuthFlow != "" && p.ModelsFetcher == nil && len(p.ModelIDs) > 0
}

// DeclaredModelEntries returns a provider's static preset models, for callers
// that need a clearly-labelled declared fallback. ok is false when no preset
// declares models for the base URL.
func DeclaredModelEntries(p CustomProvider) ([]upstreamModelEntry, bool) {
	preset, ok := presetForProvider(&p)
	if !ok || !isDeclaredCatalogPreset(preset) {
		return nil, false
	}
	seen := map[string]bool{}
	out := make([]upstreamModelEntry, 0, len(preset.ModelIDs)+len(p.ModelIDs))
	for _, id := range preset.ModelIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, upstreamModelEntry{ID: id})
		}
	}
	for _, id := range p.ModelIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, upstreamModelEntry{ID: id})
		}
	}
	return out, true
}

// connectionSecrets returns the bound connection's tokens, for redaction.
func connectionSecrets(p *CustomProvider) []string {
	conn := connections.PickConnectionForProvider(p)
	if conn == nil {
		return nil
	}
	var out []string
	for _, v := range []string{conn.AccessToken, conn.RefreshToken} {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// discoveryClient shares the egress transport, so catalogue reads use the same
// proxy pool as chat traffic.
func discoveryClient() *http.Client {
	return &http.Client{Timeout: discoveryTimeout, Transport: egress.Client.Transport}
}

// discoverAnthropicModels reads the native Anthropic /models list.
func discoverAnthropicModels(baseURL, apiKey string, headers map[string]string) ([]upstreamModelEntry, error) {
	endpoint := strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/messages") + "/models"
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := discoveryClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	entries, err := modelcatalog.ParseModels(body)
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// discoverGeminiModels reads the native Gemini model catalogue. Gemini returns
// names as "models/<id>"; the gateway keeps the bare id.
func discoverGeminiModels(baseURL, apiKey string, headers map[string]string) ([]upstreamModelEntry, error) {
	base := strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/openai")
	endpoint := base + "/models"
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("x-goog-api-key", apiKey)
	resp, err := discoveryClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]upstreamModelEntry, 0, len(payload.Models))
	for _, model := range payload.Models {
		id := strings.TrimPrefix(strings.TrimSpace(model.Name), "models/")
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, upstreamModelEntry{ID: id})
	}
	if len(out) == 0 {
		return nil, modelcatalog.ErrNoModels
	}
	return out, nil
}

// FetcherBaseForBase returns the preset catalogue base for a provider base URL.
func FetcherBaseForBase(baseURL string) string {
	return modelcatalog.FetcherBaseFor(baseURL)
}

// DiscoverQoderModels is the Qoder protocol adapter. The Qoder catalogue is
// COSY-signed with the bound account's identity, so it cannot go through the
// OpenAI-shaped path, and it needs the connection rather than a bearer key. It
// is selected by protocol in DiscoverModels.
func DiscoverQoderModels(p *CustomProvider) ([]upstreamModelEntry, error) {
	conn := connections.PickConnectionForProvider(p)
	if conn == nil {
		return nil, fmt.Errorf("%s", errConnectionUnavailable)
	}
	previousToken := conn.AccessToken
	token := previousToken
	if spec, hasSpec := connections.ProviderDeviceFlows[conn.Provider]; hasSpec {
		token = connections.ConnectionBearer(conn, spec)
	}
	if token != previousToken {
		qoder.InvalidateUserCatalogs(conn.ProviderSpecificData["userId"])
	}
	ids, err := qoder.Models(context.Background(), connections.OAuthHTTPClient(discoveryTimeout), qoder.Creds{
		UserID:       conn.ProviderSpecificData["userId"],
		AuthToken:    token,
		RefreshToken: conn.RefreshToken,
		Email:        conn.Email,
		Name:         conn.ProviderSpecificData["name"],
		UserType:     conn.ProviderSpecificData["userType"],
		OrgID:        conn.ProviderSpecificData["orgId"],
		OrgName:      conn.ProviderSpecificData["orgName"],
		MachineID:    conn.ProviderSpecificData["machineId"],
		BaseURL:      p.BaseURL,
	})
	if err != nil {
		return nil, err
	}
	out := make([]upstreamModelEntry, 0, len(ids))
	for _, id := range ids {
		// Namespace entries under qoder/ so they cannot collide with model ids
		// from other providers (Chat strips the prefix before dispatch).
		out = append(out, upstreamModelEntry{ID: "qoder/" + id})
	}
	return out, nil
}

// workBuddyAccountCatalog fetches the WorkBuddy global CLI model whitelist for
// one account. The endpoint returns the models the account may actually call,
// which is why the static preset list cannot be used as a routing contract.
var workBuddyAccountCatalog = fetchWorkBuddyAccountCatalog
var workBuddyCatalogClient = discoveryClient

func fetchWorkBuddyAccountCatalog(baseURL, token string, headers map[string]string) ([]upstreamModelEntry, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("workbuddy catalog: invalid base URL")
	}
	origin := u.Scheme + "://" + u.Host
	endpoint := origin + "/v3/config"
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	req.Header.Set("User-Agent", "WorkBuddyAI/5.5.2")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("X-Product", "SaaS")
	resp, err := workBuddyCatalogClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("workbuddy catalog HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return parseWorkBuddyCatalog(body)
}

func parseWorkBuddyCatalog(body []byte) ([]upstreamModelEntry, error) {
	var payload struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Code != 0 {
		return nil, fmt.Errorf("workbuddy catalog rejected: %d %s", payload.Code, payload.Msg)
	}
	raw := payload.Data
	var nested struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &nested) == nil && len(nested.Data) > 0 {
		raw = nested.Data
	}
	var data struct {
		Agents []struct {
			Name   string   `json:"name"`
			Models []string `json:"models"`
		} `json:"agents"`
		Models []struct {
			ID              string `json:"id"`
			MaxInputTokens  int    `json:"maxInputTokens"`
			MaxOutputTokens int    `json:"maxOutputTokens"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	var whitelist []string
	for _, agent := range data.Agents {
		if agent.Name == "cli" {
			whitelist = agent.Models
			break
		}
	}
	if len(whitelist) == 0 {
		return nil, fmt.Errorf("workbuddy catalog has no cli whitelist")
	}
	seen := map[string]bool{}
	out := make([]upstreamModelEntry, 0, len(whitelist))
	for _, id := range whitelist {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, upstreamModelEntry{ID: id})
	}
	if len(out) == 0 {
		return nil, modelcatalog.ErrNoModels
	}
	return out, nil
}
