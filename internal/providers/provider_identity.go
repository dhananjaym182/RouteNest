package providers

import (
	"fmt"
	"sort"
	"strings"

	"routenest/internal/connections"
	"routenest/internal/domain"
	"routenest/internal/providerreg"
)

// DefinitionFor resolves the built-in definition that owns p. The persisted
// definition ID wins so endpoint drift cannot change the adapter, protocol,
// declared-catalogue detection or model namespace; the base URL remains the
// compatibility fallback for records written before DefinitionID existed.
func DefinitionFor(reg *providerreg.Registry, p *CustomProvider) (providerreg.Preset, bool) {
	if p == nil {
		return providerreg.Preset{}, false
	}
	if id := strings.TrimSpace(p.DefinitionID); id != "" {
		if definition, ok := reg.Get(id); ok {
			return definition, true
		}
	}
	ids := reg.ByBaseURL(p.BaseURL)
	if len(ids) == 0 {
		return providerreg.Preset{}, false
	}
	return reg.Get(ids[0])
}

// EffectiveAuthType returns the provider's credential mode. An explicit value
// always wins. Legacy records are inferred once, in this order: bound
// connections, stored API key, the definition's login flow, then API key.
func EffectiveAuthType(p *CustomProvider) string {
	if p == nil {
		return domain.ProviderAuthTypeAPIKey
	}
	switch strings.ToLower(strings.TrimSpace(p.AuthType)) {
	case domain.ProviderAuthTypeOAuth:
		return domain.ProviderAuthTypeOAuth
	case domain.ProviderAuthTypeAPIKey:
		return domain.ProviderAuthTypeAPIKey
	}
	if len(connections.ProviderConnIDs(p)) > 0 {
		return domain.ProviderAuthTypeOAuth
	}
	if strings.TrimSpace(p.APIKey) != "" {
		return domain.ProviderAuthTypeAPIKey
	}
	if definition, ok := DefinitionFor(providerreg.Builtin(), p); ok && definition.AuthFlow != "" {
		return domain.ProviderAuthTypeOAuth
	}
	return domain.ProviderAuthTypeAPIKey
}

// canonicalProviderBaseURL returns the definition endpoint for OAuth login
// presets so a drifted stored URL cannot change the protocol path those
// upstreams require.
func canonicalProviderBaseURL(p *CustomProvider) string {
	if p == nil {
		return ""
	}
	if definition, ok := DefinitionFor(providerreg.Builtin(), p); ok && definition.AuthFlow != "" && definition.BaseURL != "" {
		return strings.TrimRight(definition.BaseURL, "/")
	}
	return strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
}

// definitionForImport resolves the built-in definition implied by a model
// preview request. An explicit definition ID wins, then the auth flow, then the
// base URL.
func definitionForImport(src ImportSource) (providerreg.Preset, bool) {
	reg := providerreg.Builtin()
	if id := strings.TrimSpace(src.DefinitionID); id != "" {
		if definition, ok := reg.Get(id); ok {
			return definition, true
		}
	}
	if flow := strings.TrimSpace(src.AuthFlow); flow != "" {
		if ids := reg.ByAuthFlow(flow); len(ids) > 0 {
			if definition, ok := reg.Get(ids[0]); ok {
				return definition, true
			}
		}
	}
	if base := strings.TrimSpace(src.BaseURL); base != "" {
		if ids := reg.ByBaseURL(base); len(ids) > 0 {
			if definition, ok := reg.Get(ids[0]); ok {
				return definition, true
			}
		}
	}
	return providerreg.Preset{}, false
}

// definitionAuthFlows returns the login flows a definition accepts.
func definitionAuthFlows(definition providerreg.Preset) map[string]bool {
	allowed := map[string]bool{}
	if definition.AuthFlow != "" {
		allowed[definition.AuthFlow] = true
	}
	for _, flow := range definition.AuthFlows {
		if flow != "" {
			allowed[flow] = true
		}
	}
	return allowed
}

// validateProviderConnections rejects a bound account that authenticates a
// different service than the provider definition, and OAuth mode on a
// definition that declares no login flow. An OAuth provider with no bound
// accounts is allowed: it stays saved but is credential-ineligible until an
// account is bound.
func validateProviderConnections(p *CustomProvider) error {
	ids := connections.ProviderConnIDs(p)
	if len(ids) == 0 {
		return nil
	}
	definition, ok := DefinitionFor(providerreg.Builtin(), p)
	if !ok {
		return nil
	}
	allowed := definitionAuthFlows(definition)
	if len(allowed) == 0 {
		if EffectiveAuthType(p) == domain.ProviderAuthTypeOAuth {
			return fmt.Errorf("provider definition %q has no OAuth login flow", definition.ID)
		}
		return nil
	}
	serviceByID := map[string]string{}
	for _, conn := range connections.ListConnections() {
		serviceByID[conn.ID] = conn.Provider
	}
	flows := make([]string, 0, len(allowed))
	for flow := range allowed {
		flows = append(flows, flow)
	}
	sort.Strings(flows)
	for _, id := range ids {
		service := serviceByID[id]
		if service == "" {
			continue
		}
		if !allowed[service] {
			return fmt.Errorf("connection %s authenticates %q; provider %q requires %s", id, service, definition.ID, strings.Join(flows, " or "))
		}
	}
	return nil
}

// applyImportOverrides lets a preview test the credentials and definition
// currently selected in the editor instead of the last saved snapshot.
func applyImportOverrides(prov *CustomProvider, src ImportSource) {
	if prov == nil {
		return
	}
	if src.ConnectionIDs != nil {
		prov.ConnectionIDs = append([]string(nil), src.ConnectionIDs...)
	}
	if authType := strings.ToLower(strings.TrimSpace(src.AuthType)); authType != "" {
		prov.AuthType = authType
	}
	if definitionID := strings.TrimSpace(src.DefinitionID); definitionID != "" {
		prov.DefinitionID = definitionID
	}
	if definition, ok := definitionForImport(src); ok {
		if prov.DefinitionID == "" {
			prov.DefinitionID = definition.ID
		}
		if definition.BaseURL != "" && (definition.AuthFlow != "" || isDeclaredCatalogPreset(definition)) {
			prov.BaseURL = strings.TrimRight(definition.BaseURL, "/")
		}
	}
	if prov.AuthType == "" {
		prov.AuthType = EffectiveAuthType(prov)
	}
}

// applyLegacyProviderIdentity fills the explicit identity fields in memory for
// records written before they existed. Load never persists this migration; the
// next explicit save does.
func applyLegacyProviderIdentity(list []*CustomProvider) {
	for _, p := range list {
		if p == nil {
			continue
		}
		if p.ConnectionID != "" {
			found := false
			for _, id := range p.ConnectionIDs {
				if id == p.ConnectionID {
					found = true
					break
				}
			}
			if !found {
				p.ConnectionIDs = append(p.ConnectionIDs, p.ConnectionID)
			}
			p.ConnectionID = ""
		}
		if strings.TrimSpace(p.DefinitionID) == "" {
			if ids := providerreg.Builtin().ByBaseURL(p.BaseURL); len(ids) > 0 {
				p.DefinitionID = ids[0]
			}
		}
		if strings.TrimSpace(p.AuthType) == "" {
			p.AuthType = EffectiveAuthType(p)
		}
	}
}
