package providers

import (
	"strings"

	"routenest/internal/providerreg"
	"routenest/internal/upstream/wire"
)

// NormalizeAPIProtocol validates a manually selected upstream protocol. It
// accepts the canonical names and their common aliases, maps plain OpenAI chat
// to the empty value (the historical default) and rejects anything else so a
// typo cannot silently change the wire format.
func NormalizeAPIProtocol(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "openai", "openai-chat", "chat", "chat-completions", "completions":
		return "", true
	case "openai-responses", "responses", "openai_responses":
		return wire.ProtocolResponses, true
	case "anthropic", "anthropic-messages", "claude":
		return wire.ProtocolAnthropic, true
	case "gemini", "google", "google-gemini", "generatecontent":
		return wire.ProtocolGemini, true
	}
	return "", false
}

// Protocol returns the transport protocol for a provider, or "" for plain
// OpenAI-compatible chat. A definition that mandates a protocol (for example
// Qoder's signed transport) wins; otherwise the provider's explicit choice is
// authoritative, and the base URL is only the legacy fallback.
func Protocol(p *CustomProvider) string {
	if p == nil {
		return ""
	}
	if definition, ok := DefinitionFor(providerreg.Builtin(), p); ok && definition.Protocol != "" {
		return definition.Protocol
	}
	if protocol, ok := NormalizeAPIProtocol(p.APIProtocol); ok && protocol != "" {
		return protocol
	}
	return ""
}
