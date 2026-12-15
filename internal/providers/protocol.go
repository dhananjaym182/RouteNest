package providers

import "routenest/internal/providerreg"

// Protocol returns the transport protocol for a provider, or "" for plain
// OpenAI-compatible chat. The persisted definition ID is authoritative; the
// base URL is only the legacy fallback.
func Protocol(p *CustomProvider) string {
	if p == nil {
		return ""
	}
	if definition, ok := DefinitionFor(providerreg.Builtin(), p); ok {
		return definition.Protocol
	}
	return ""
}
