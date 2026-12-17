package connections

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestUpsertPreservesRefreshTokenIdentityAndUsage(t *testing.T) {
	withTestConnections(t, func() {
		first := UpsertConnection(&Connection{
			Provider: "kimi-coding", AccessToken: "old", RefreshToken: "rt-1", Email: "",
			Status: "active", ProviderSpecificData: map[string]string{
				"accountId": "subject-1", "deviceId": "device-1", "orgId": "org-1",
			},
		})
		first.UsageCount = 9
		second := UpsertConnection(&Connection{
			Provider: "kimi-coding", AccessToken: "new", Email: "user@example.test",
			Status: "active", ProviderSpecificData: map[string]string{"accountId": "subject-1"},
		})
		if second.ID != first.ID {
			t.Fatalf("account-id re-login created a duplicate: %s vs %s", first.ID, second.ID)
		}
		if second.RefreshToken != "rt-1" {
			t.Fatalf("refresh token was overwritten with empty: %q", second.RefreshToken)
		}
		if second.ProviderSpecificData["deviceId"] != "device-1" || second.ProviderSpecificData["orgId"] != "org-1" {
			t.Fatalf("stable identity was not preserved: %+v", second.ProviderSpecificData)
		}
		if second.UsageCount != 9 {
			t.Fatalf("usage history was not preserved: %d", second.UsageCount)
		}
	})
}

func TestProviderRequestHeadersBindClientIdentity(t *testing.T) {
	conn := &Connection{ID: "c1", ProviderSpecificData: map[string]string{
		"deviceId": "device-1", "orgId": "org-1",
	}}
	codebuddy := ProviderRequestHeaders(conn, ProviderDeviceFlows["codebuddy-cn"])
	if codebuddy["X-Request-ID"] == "" || codebuddy["X-Conversation-ID"] == "" {
		t.Fatalf("codebuddy headers missing: %+v", codebuddy)
	}
	if codebuddy["X-Request-ID"] != codebuddy["X-Conversation-Request-ID"] || codebuddy["X-Conversation-ID"] == codebuddy["X-Request-ID"] {
		t.Fatalf("codebuddy ids are not paired correctly: %+v", codebuddy)
	}
	kimi := ProviderRequestHeaders(conn, ProviderDeviceFlows["kimi-coding"])
	if kimi["X-Msh-Device-Id"] != "device-1" || kimi["X-Msh-Platform"] == "" {
		t.Fatalf("kimi headers missing: %+v", kimi)
	}
	github := ProviderRequestHeaders(conn, ProviderDeviceFlows["github"])
	if github["copilot-integration-id"] != "vscode-chat" || github["x-request-id"] == "" {
		t.Fatalf("github headers missing: %+v", github)
	}
	kiloConn := &Connection{ProviderSpecificData: map[string]string{"orgId": "org-9"}}
	kilo := ProviderRequestHeaders(kiloConn, ProviderDeviceFlows["kilocode"])
	if kilo["X-Kilocode-OrganizationID"] != "org-9" {
		t.Fatalf("kilo org header missing: %+v", kilo)
	}
}

func TestConcurrentRFCRefreshRunsOnce(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.Header.Get("X-Msh-Device-Id") != "device-1" {
			t.Errorf("missing kimi auth header: %v", r.Header)
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at-new", "refresh_token": "rt-new", "expires_in": 3600})
	}))
	defer server.Close()

	spec := deviceFlowSpec{
		Mode: "rfc8628", TokenURL: server.URL, ClientID: "cid",
		AuthHeaders: map[string]string{"X-Msh-Device-Id": "$deviceId"},
	}
	withTestConnections(t, func() {
		conn := UpsertConnection(&Connection{
			Provider: "kimi-coding", AccessToken: "old", RefreshToken: "rt-old",
			ExpiresAt: time.Now().Add(30 * time.Second).UnixMilli(), Status: "active",
			ProviderSpecificData: map[string]string{"deviceId": "device-1"},
		})
		base := *conn
		base.ProviderSpecificData = map[string]string{"deviceId": "device-1"}
		var wg sync.WaitGroup
		results := make(chan string, 12)
		for i := 0; i < 12; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				copy := base
				copy.ProviderSpecificData = map[string]string{"deviceId": "device-1"}
				results <- ConnectionBearer(&copy, spec)
			}()
		}
		wg.Wait()
		close(results)
		for token := range results {
			if token != "at-new" && token != "old" {
				t.Fatalf("unexpected token %q", token)
			}
		}
		if got := atomic.LoadInt32(&calls); got != 1 {
			t.Fatalf("refresh calls = %d, want 1", got)
		}
	})
}

func TestCodeBuddyRefreshUsesHeaderToken(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if got := r.Header.Get("X-Refresh-Token"); got != "rt-old" {
			t.Errorf("refresh token header = %q", got)
		}
		if got := r.Header.Get("X-Domain"); got != "copilot.tencent.com" {
			t.Errorf("domain header = %q", got)
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
			"accessToken": "at-new", "refreshToken": "rt-new", "expiresIn": 3600,
		}})
	}))
	defer server.Close()

	spec := deviceFlowSpec{
		Mode: "state-poll", RefreshMode: "codebuddy", RefreshURL: server.URL,
		StateURL:  "https://copilot.tencent.com/v2/plugin/auth/state",
		UserAgent: "CLI/test", RefreshHeaders: map[string]string{
			"X-Refresh-Token": "$refreshToken", "X-Domain": "$host", "User-Agent": "$userAgent",
		},
	}
	withTestConnections(t, func() {
		conn := UpsertConnection(&Connection{
			Provider: "codebuddy-cn", AccessToken: "old", RefreshToken: "rt-old",
			ExpiresAt: time.Now().Add(time.Minute).UnixMilli(), Status: "active",
		})
		if got := ConnectionBearer(conn, spec); got != "at-new" {
			t.Fatalf("bearer = %q", got)
		}
		if calls != 1 {
			t.Fatalf("refresh calls = %d", calls)
		}
		ConnectionsMu.Lock()
		stored := connections[0]
		ConnectionsMu.Unlock()
		if stored.AccessToken != "at-new" || stored.RefreshToken != "rt-new" {
			t.Fatalf("refreshed pair not persisted: %+v", stored)
		}
	})
}

func TestConnectionWithoutCatalogueEndpointIsNotMarkedReauth(t *testing.T) {
	withTestConnections(t, func() {
		conn := UpsertConnection(&Connection{
			Provider: "codebuddy-cn", AccessToken: "t", Status: "active",
		})
		result, found := TestConnection(conn.ID)
		if !found || result.Error == "" {
			t.Fatalf("result = %+v found=%v", result, found)
		}
		ConnectionsMu.Lock()
		status := connections[0].Status
		ConnectionsMu.Unlock()
		if status != "active" {
			t.Fatalf("connection status changed to %q", status)
		}
	})
}

func TestWorkBuddyRequestHeadersBindAccountIdentity(t *testing.T) {
	spec := ProviderDeviceFlows["workbuddy"]
	conn := &Connection{ID: "wb1", ProviderSpecificData: map[string]string{
		"userId": "uid-1", "enterpriseId": "ent-1", "domain": "www.workbuddy.ai",
	}}
	headers := ProviderRequestHeaders(conn, spec)
	for key, want := range map[string]string{
		"X-User-Id": "uid-1", "X-Enterprise-Id": "ent-1", "X-Domain": "www.workbuddy.ai",
		"X-Agent-Purpose": "conversation", "X-Product": "SaaS",
		"Origin": "https://www.workbuddy.ai",
	} {
		if headers[key] != want {
			t.Errorf("%s = %q, want %q", key, headers[key], want)
		}
	}
	if headers["X-No-User-Id"] != "" || headers["X-No-Enterprise-Id"] != "" {
		t.Errorf("identity markers sent alongside identity: %v", headers)
	}

	// A legacy connection without the account profile still has to send the
	// explicit "no identity" markers and the endpoint domain.
	legacy := ProviderRequestHeaders(&Connection{ID: "wb2"}, spec)
	if legacy["X-No-User-Id"] != "true" || legacy["X-No-Enterprise-Id"] != "true" {
		t.Errorf("legacy headers = %v", legacy)
	}
	if legacy["X-Domain"] != "www.workbuddy.ai" {
		t.Errorf("legacy domain = %q", legacy["X-Domain"])
	}
}
