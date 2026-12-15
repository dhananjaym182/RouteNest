package routing

import (
	"testing"

	"routenest/internal/domain"
	"routenest/internal/providers"
)

// An OAuth provider whose last account was deleted must stay
// credential-required so planning excludes it instead of dispatch failing.
func TestSnapshotCredentialPolicyOAuthAlwaysRequired(t *testing.T) {
	got := snapshotCredentialPolicy([]providers.CustomProvider{
		{ID: "unbound", AuthType: domain.ProviderAuthTypeOAuth},
		{ID: "bound", AuthType: domain.ProviderAuthTypeOAuth, ConnectionIDs: []string{"c1"}},
		{ID: "key", AuthType: domain.ProviderAuthTypeAPIKey, APIKey: "k"},
		{ID: "public", AuthType: domain.ProviderAuthTypeAPIKey},
	})
	for id, want := range map[domain.ProviderInstanceID]bool{
		"unbound": true, "bound": true, "key": true, "public": false,
	} {
		if got[id] != want {
			t.Errorf("credential required[%s] = %v, want %v", id, got[id], want)
		}
	}
}
