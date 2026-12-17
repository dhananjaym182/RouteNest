package providers

// Package-local test composition. Production installs these seams through
// internal/app; tests install explicit fakes so they never depend on package
// init or on a silent fallback.

import (
	"errors"
	"net/http"
	"time"

	"routenest/internal/budget"
	"routenest/internal/config"
	"routenest/internal/connections"
	"routenest/internal/egress"
)

func init() {
	_ = budget.Publish(budget.NewStore(newTestBudgetBackend(), nil, budget.Options{Now: time.Now}))
	ConfigProvider = func() *config.Proxy { return config.DefaultProxy() }
	egress.ConfigProvider = func() *config.Proxy { return config.DefaultProxy() }
	TransportProvider = func() http.RoundTripper { return http.DefaultTransport }
	connections.RegisterProviderRefPruner(PruneConnectionRefs)
	// Unit tests never call the live WorkBuddy account catalogue; the declared
	// fallback stays the deterministic behaviour they assert.
	workBuddyAccountCatalog = func(string, string, map[string]string) ([]upstreamModelEntry, error) {
		return nil, errors.New("workbuddy catalogue disabled in tests")
	}
}
