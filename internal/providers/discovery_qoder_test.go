package providers

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"routenest/internal/connections"
	"routenest/internal/deviceflow"
	"routenest/internal/modelcatalog"
)

// fakeTransport answers every outbound request in-process and records it.
type fakeTransport struct {
	mu       sync.Mutex
	requests []*http.Request
	respond  func(r *http.Request) (int, string)
}

func (f *fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.mu.Unlock()
	status, body := f.respond(r)
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}, nil
}

func (f *fakeTransport) seen() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.requests...)
}

// installFakeHTTP routes the connection OAuth client through transport.
func installFakeHTTP(t *testing.T, transport http.RoundTripper) {
	t.Helper()
	old := connections.HTTPClient
	connections.HTTPClient = &http.Client{Transport: transport}
	t.Cleanup(func() { connections.HTTPClient = old })
}

// qoderConnection creates a usable Qoder login connection with a unique identity
// so cached catalog state cannot cross test cases.
func qoderConnection(t *testing.T, userID string) *connections.Connection {
	t.Helper()
	conn := connections.UpsertConnection(&connections.Connection{
		Provider:    "qoder",
		AuthType:    "device",
		Email:       userID + "@example.invalid",
		AccessToken: "token-" + userID,
		Status:      "active",
		ProviderSpecificData: map[string]string{
			"userId":    userID,
			"machineId": "machine-" + userID,
		},
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })
	return conn
}

// Characterization of the signed Qoder catalogue path: a qoder-protocol provider
// reads /algo/api/v2/model/list with COSY headers and never probes an OpenAI
// /models endpoint.
func TestQoderSignedDiscoveryCharacterization(t *testing.T) {
	conn := qoderConnection(t, "uid-phase3-characterize")
	ft := &fakeTransport{respond: func(r *http.Request) (int, string) {
		return http.StatusOK, `{"chat":[{"key":"auto","enable":true},{"key":"performance","enable":true},{"key":"internal-hidden","enable":false}]}`
	}}
	installFakeHTTP(t, ft)

	p := &CustomProvider{ID: "qoder-char", Name: "Qoder", BaseURL: "https://api3.qoder.sh", ConnectionID: conn.ID, Enabled: true}
	if got := Protocol(p); got != "qoder" {
		t.Fatalf("Protocol = %q, want qoder", got)
	}

	entries, err := DiscoverModels(*p, DiscoveryOverrides{})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	var ids []string
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, ",") != "qoder/auto,qoder/performance" {
		t.Fatalf("ids = %v, disabled catalog entries must not be advertised", ids)
	}

	reqs := ft.seen()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want exactly one catalogue read", len(reqs))
	}
	r := reqs[0]
	if r.URL.Path != "/algo/api/v2/model/list" {
		t.Errorf("path = %q", r.URL.Path)
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer COSY.") {
		t.Errorf("Authorization = %q, want a COSY-signed bearer", r.Header.Get("Authorization"))
	}
	if got := r.Header.Get("Cosy-User"); got != "uid-phase3-characterize" {
		t.Errorf("Cosy-User = %q", got)
	}
	if r.Header.Get("Cosy-Key") == "" || r.Header.Get("Cosy-Date") == "" {
		t.Error("COSY signing headers missing")
	}
}

func TestFreshQoderOAuthDiscoversEnabledCLIModels(t *testing.T) {
	const flow = "qoder-reference-fresh"
	oldSpec, hadSpec := connections.ProviderDeviceFlows[flow]
	connections.ProviderDeviceFlows[flow] = deviceflow.Spec{
		Mode: "qoder", LoginURL: "https://qoder.com/device/selectAccounts",
		TokenURL:   "https://openapi.qoder.sh/api/v1/deviceToken/poll",
		RefreshURL: "https://openapi.qoder.sh/api/v1/deviceToken/refresh",
		ClientID:   "e883ade2-e6e3-4d6d-adf7-f92ceff5fdcb", NonceStyle: "hex",
		ProfileURL: "https://openapi.qoder.sh/api/v1/userinfo",
		EmailPath:  "email", UserIDPath: "id", NamePath: "name", UserTypePath: "user_type",
		OrgIDPath: "organization_id", OrgNamePath: "organization_name",
		UserAgent: "Qoder/1.1.75", PollUserAgent: "QoderWork", IntervalSec: 1,
	}
	t.Cleanup(func() {
		if hadSpec {
			connections.ProviderDeviceFlows[flow] = oldSpec
		} else {
			delete(connections.ProviderDeviceFlows, flow)
		}
	})

	ft := &fakeTransport{respond: func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/api/v1/deviceToken/poll":
			if r.Method != http.MethodGet || r.Host != "openapi.qoder.sh" || r.Header.Get("User-Agent") != "QoderWork" ||
				r.Header.Get("Authorization") != "" || r.URL.Query().Get("challenge_method") != "S256" ||
				r.URL.Query().Get("nonce") == "" || r.URL.Query().Get("verifier") == "" {
				t.Errorf("poll request does not match Qoder OAuth: %s %s headers=%v", r.Method, r.URL, r.Header)
			}
			return http.StatusOK, `{"device_token":"dt-fresh-reference","refresh_token":"drt-fresh-reference","user_id":"poll-user","expires_in":2592000000}`
		case "/api/v1/userinfo":
			if r.Header.Get("Authorization") != "Bearer dt-fresh-reference" || r.Header.Get("User-Agent") != "Qoder/1.1.75" {
				t.Errorf("profile request identity is incorrect: %v", r.Header)
			}
			return http.StatusOK, `{"id":"fresh-profile-user","name":"Fresh User","email":"fresh-qoder@example.invalid","user_type":"personal_professional","organization_id":"org-fresh","organization_name":"Fresh Org"}`
		case "/algo/api/v2/model/list":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read model-list body: %v", err)
			}
			if r.Method != http.MethodGet || r.Host != "api3.qoder.sh" || r.URL.Query().Get("Encode") != "1" || string(body) != "$kwm" {
				t.Errorf("model-list request = %s %s body=%q", r.Method, r.URL, body)
			}
			for key, want := range map[string]string{
				"Content-Type": "application/json", "Accept-Encoding": "identity", "Cosy-Business-Product": "cli",
				"Cosy-Clienttype": "5", "Cosy-Scene": "assistant", "User-Agent": "undici",
			} {
				if got := r.Header.Get(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer COSY.") {
				t.Errorf("model-list Authorization = %q", r.Header.Get("Authorization"))
			}
			for _, token := range []string{"dt-fresh-reference", "drt-fresh-reference", "fresh-profile-user"} {
				if strings.Contains(r.Header.Get("Authorization"), token) {
					t.Errorf("model-list Authorization exposed plaintext identity material")
				}
			}
			return http.StatusOK, `{"chat":[{"key":"fresh-enabled-model","enable":true}]}`
		default:
			t.Errorf("unexpected Qoder request: %s", r.URL)
			return http.StatusNotFound, `{}`
		}
	}}
	installFakeHTTP(t, ft)

	started, err := connections.StartProviderLogin(flow)
	if err != nil {
		t.Fatal(err)
	}
	authURL, err := url.Parse(started.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	nonce := authURL.Query().Get("nonce")
	if authURL.Scheme != "https" || authURL.Host != "qoder.com" || authURL.Path != "/device/selectAccounts" ||
		authURL.Query().Get("client_id") != "e883ade2-e6e3-4d6d-adf7-f92ceff5fdcb" ||
		authURL.Query().Get("redirect_uri") != "" || len(nonce) != 32 || strings.Contains(nonce, "-") {
		t.Fatalf("authorization URL = %q", started.AuthURL)
	}

	var status connections.LoginStatus
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		status, ok = connections.ProviderLoginStatus(started.SessionID)
		if !ok {
			t.Fatal("Qoder login session disappeared")
		}
		if status.Done {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !status.Done || !status.Success || status.Connection == nil {
		t.Fatalf("login status = %+v", status)
	}
	t.Cleanup(func() { connections.RemoveConnection(status.Connection.ID) })
	if status.Connection.AccessToken != "" || status.Connection.RefreshToken != "" ||
		status.Connection.ProviderSpecificData["userId"] != "fresh-profile-user" ||
		status.Connection.ProviderSpecificData["name"] != "Fresh User" {
		t.Fatalf("saved redacted connection = %+v", status.Connection)
	}

	entries, err := DiscoverModels(CustomProvider{
		ID: "qoder-fresh", Name: "Qoder", BaseURL: "https://api3.qoder.sh",
		ConnectionID: status.Connection.ID, Enabled: true,
	}, DiscoveryOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != "qoder/fresh-enabled-model" {
		t.Fatalf("entries = %+v", entries)
	}
	for _, request := range ft.seen() {
		if strings.Contains(request.URL.Path, "jobToken") {
			t.Fatalf("OAuth device login must not exchange to job tokens: %s", request.URL)
		}
	}
}

func TestQoderDraftPreviewUsesSelectedOAuthConnection(t *testing.T) {
	conn := qoderConnection(t, "uid-draft-preview")
	ft := &fakeTransport{respond: func(r *http.Request) (int, string) {
		return http.StatusOK, `{"chat":[{"key":"account-model","enable":true},{"key":"hidden-model","enable":false}]}`
	}}
	installFakeHTTP(t, ft)

	batch, err := PreviewImport(ImportSource{
		Name: "Qoder", BaseURL: "https://api3.qoder.sh", AuthFlow: "qoder",
		ConnectionIDs: []string{conn.ID},
	})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	if len(batch.Items) != 1 || batch.Items[0].ModelID != "qoder/account-model" || batch.Items[0].Action != "add" {
		t.Fatalf("items = %+v, want only the connected account's enabled model", batch.Items)
	}
	if batch.Items[0].Signal != modelcatalog.TierSignalPaidDefault {
		t.Fatalf("signal = %q, want unknown Qoder pricing to remain paid-default", batch.Items[0].Signal)
	}
}

func TestQoderSavedProviderDiscoveryUsesAccountVisibleScenes(t *testing.T) {
	conn := qoderConnection(t, "uid-saved-provider")
	ft := &fakeTransport{respond: func(r *http.Request) (int, string) {
		return http.StatusOK, `{"chat":[{"key":"legacy-hidden","enable":false}],"app":[{"key":"account-model","enable":1}]}`
	}}
	installFakeHTTP(t, ft)

	provider := &CustomProvider{
		ID: "qoder-saved", Name: "Qoder", BaseURL: "https://api3.qoder.sh",
		ConnectionIDs: []string{conn.ID}, Enabled: true,
	}
	installProviders(t, provider)

	entries, err := DiscoverModels(*provider, DiscoveryOverrides{})
	if err != nil {
		t.Fatalf("DiscoverModels: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != "qoder/account-model" {
		t.Fatalf("entries = %+v, want the saved OAuth account's enabled app model", entries)
	}
	requests := ft.seen()
	if len(requests) != 1 || requests[0].URL.Query().Get("Encode") != "1" {
		t.Fatalf("requests = %+v, want the encoded catalog endpoint", requests)
	}
	for key, want := range map[string]string{
		"Cosy-Business-Product": "cli", "Cosy-Clienttype": "5", "Cosy-Scene": "assistant",
	} {
		if got := requests[0].Header.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestQoderSavedProviderRestoresDeviceCredentialBeforeDiscovery(t *testing.T) {
	userID := "uid-device-credential-restore"
	conn := connections.UpsertConnection(&connections.Connection{
		Provider: "qoder", AuthType: "device_code", Email: userID + "@example.invalid",
		AccessToken: "jt-wrong", RefreshToken: "jrt-wrong", Status: "active",
		ProviderSpecificData: map[string]string{
			"userId": userID, "machineId": "machine-" + userID,
			"deviceToken": "dt-live", "deviceRefreshToken": "drt-live",
		},
	})
	t.Cleanup(func() { connections.RemoveConnection(conn.ID) })
	ft := &fakeTransport{respond: func(r *http.Request) (int, string) {
		if r.URL.Path != "/algo/api/v2/model/list" {
			t.Fatalf("unexpected Qoder request %s", r.URL.String())
		}
		return http.StatusOK, `{"chat":[{"key":"live-account-model","enable":true}]}`
	}}
	installFakeHTTP(t, ft)

	provider := &CustomProvider{
		ID: "qoder-restored", Name: "Qoder", BaseURL: "https://api3.qoder.sh",
		ConnectionIDs: []string{conn.ID}, Enabled: true,
	}
	entries, err := DiscoverModels(*provider, DiscoveryOverrides{})
	if err != nil {
		t.Fatalf("DiscoverModels: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != "qoder/live-account-model" {
		t.Fatalf("entries = %+v", entries)
	}
	requests := ft.seen()
	if len(requests) != 1 {
		t.Fatalf("requests = %+v", requests)
	}
}
