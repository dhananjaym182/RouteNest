package qoder

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

var testCreds = Creds{
	UserID:    "user-123",
	AuthToken: "dt-test-token",
	Email:     "dev@example.com",
	Name:      "Dev",
	MachineID: "11111111-2222-4333-8444-555555555555",
	BaseURL:   "https://api3.qoder.sh",
}

func TestBuildCosyHeaders(t *testing.T) {
	body := []byte(`{"encoded":"payload"}`)
	rawURL := ChatURL(testCreds.BaseURL)

	h, err := buildCosyHeaders(body, rawURL, testCreds)
	if err != nil {
		t.Fatalf("buildCosyHeaders: %v", err)
	}

	required := []string{
		"Authorization", "Cosy-Key", "Cosy-User", "Cosy-Date", "Cosy-Version",
		"Cosy-Machineid", "Cosy-Machinetoken", "Cosy-Machinetype", "Cosy-Machineos",
		"Cosy-Clienttype", "Cosy-Clientip", "Cosy-Data-Policy", "Cosy-Business-Product",
		"Cosy-Business-Type", "Cosy-Scene", "Login-Version", "User-Agent",
	}
	if len(h) != len(required) {
		t.Errorf("header count = %d, want %d (%v)", len(h), len(required), h)
	}
	for _, key := range required {
		if _, ok := h[key]; !ok {
			t.Errorf("missing header %q", key)
		}
	}

	for _, key := range []string{
		"Cosy-Bodyhash", "Cosy-Bodylength", "Cosy-Sigpath", "Cosy-Organization-Id",
		"Cosy-Organization-Tags", "X-Request-Id",
	} {
		if values := h.Values(key); len(values) != 0 {
			t.Errorf("unsupported reference header %s = %v", key, values)
		}
	}

	auth := h.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer COSY.") {
		t.Fatalf("Authorization = %q, want Bearer COSY. prefix", auth)
	}
	parts := strings.Split(auth, ".")
	if len(parts) != 3 {
		t.Fatalf("Authorization has %d dot-separated parts, want 3: %q", len(parts), auth)
	}
	payloadJSON, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("payload is not base64: %v", err)
	}
	var payload struct {
		Version     string `json:"version"`
		RequestID   string `json:"requestId"`
		Info        string `json:"info"`
		CosyVersion string `json:"cosyVersion"`
		IDEVersion  string `json:"ideVersion"`
	}
	if err := json.Unmarshal(payloadJSON, &payload); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	if payload.Version != "v1" || payload.CosyVersion != ideVersion || payload.IDEVersion != "" {
		t.Errorf("unexpected payload metadata: %+v", payload)
	}
	if payload.RequestID == "" || payload.Info == "" {
		t.Errorf("payload requestId/info must be non-empty: %+v", payload)
	}

	sigPath := "/api/v2/service/pro/sse/agent_chat_generation"
	sigInput := parts[1] + "\n" + h.Get("Cosy-Key") + "\n" + h.Get("Cosy-Date") + "\n" + string(body) + "\n" + sigPath
	if got, want := parts[2], fmt.Sprintf("%x", md5.Sum([]byte(sigInput))); got != want {
		t.Errorf("COSY signature = %q, want %q", got, want)
	}
	if got := h.Get("Cosy-User"); got != testCreds.UserID {
		t.Errorf("Cosy-User = %q, want %q", got, testCreds.UserID)
	}
	if got := h.Get("Cosy-Machineid"); got != testCreds.MachineID {
		t.Errorf("Cosy-Machineid = %q, want %q", got, testCreds.MachineID)
	}
	for key, want := range map[string]string{
		"Cosy-Business-Product": "cli", "Cosy-Business-Type": "agent",
		"Cosy-Clienttype": "5", "Cosy-Data-Policy": "agree",
		"Cosy-Scene": "assistant", "User-Agent": "undici",
	} {
		if got := h.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	// RSA-1024 wrapped key: 128 bytes.
	keyBytes, err := base64.StdEncoding.DecodeString(h.Get("Cosy-Key"))
	if err != nil {
		t.Fatalf("Cosy-Key is not base64: %v", err)
	}
	if len(keyBytes) != 128 {
		t.Errorf("wrapped key length = %d, want 128", len(keyBytes))
	}

	// Parsing the URL ourselves must agree with the path used in the signature.
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sigPath, strings.TrimPrefix(u.Path, "/algo"); got != want {
		t.Errorf("signed path = %q, want %q", got, want)
	}
}

func TestGenerateAESKeyUsesSixteenHexCharacters(t *testing.T) {
	key, err := generateAESKey()
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 16 || strings.Trim(key, "0123456789abcdef") != "" {
		t.Fatalf("AES key = %q, want 16 lowercase hex characters", key)
	}
}

func TestCosySigningJSONUsesSortedCompactKeys(t *testing.T) {
	creds := testCreds
	creds.RefreshToken = "drt-test-token"
	creds.UserType = "personal_professional"
	creds.OrgID = "org-1"
	creds.OrgName = "Org One"
	userJSON, err := marshalCosyUserInfo(creds)
	if err != nil {
		t.Fatal(err)
	}
	wantUser := `{"aid":"user-123","name":"Dev","organization_id":"org-1","organization_name":"Org One","refresh_token":"drt-test-token","security_oauth_token":"dt-test-token","uid":"user-123","user_type":"personal_professional","yx_uid":""}`
	if string(userJSON) != wantUser {
		t.Fatalf("user JSON = %s, want %s", userJSON, wantUser)
	}
	payloadJSON, err := marshalCosyPayload(cosyPayload{
		CosyVersion: ideVersion, IDEVersion: "", Info: "encrypted", RequestID: "request-1", Version: "v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantPayload := `{"cosyVersion":"1.1.75","ideVersion":"","info":"encrypted","requestId":"request-1","version":"v1"}`
	if string(payloadJSON) != wantPayload {
		t.Fatalf("payload JSON = %s, want %s", payloadJSON, wantPayload)
	}
}

func TestBuildCosyHeadersFreshNonces(t *testing.T) {
	body := []byte(`{}`)
	rawURL := ChatURL(testCreds.BaseURL)
	first, err := buildCosyHeaders(body, rawURL, testCreds)
	if err != nil {
		t.Fatal(err)
	}
	second, err := buildCosyHeaders(body, rawURL, testCreds)
	if err != nil {
		t.Fatal(err)
	}
	if first.Get("Authorization") == second.Get("Authorization") {
		t.Error("Authorization must change per request")
	}
	if first.Get("Cosy-Key") != second.Get("Cosy-Key") {
		t.Error("COSY session key must be reused for unchanged account credentials")
	}
	changed := testCreds
	changed.AuthToken = "dt-reconnected-token"
	third, err := buildCosyHeaders(body, rawURL, changed)
	if err != nil {
		t.Fatal(err)
	}
	if third.Get("Cosy-Key") == first.Get("Cosy-Key") {
		t.Error("COSY session key must rotate when the access token changes")
	}
}

func TestBuildCosyHeadersSigPathWithoutAlgo(t *testing.T) {
	const rawURL = "https://api3.qoder.sh/api/v2/model/list"
	h, err := buildCosyHeaders(nil, rawURL, testCreds)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(h.Get("Authorization"), ".")
	if len(parts) != 3 {
		t.Fatalf("Authorization = %q", h.Get("Authorization"))
	}
	sigInput := parts[1] + "\n" + h.Get("Cosy-Key") + "\n" + h.Get("Cosy-Date") + "\n\n" + computeSigPath(rawURL)
	if got, want := parts[2], fmt.Sprintf("%x", md5.Sum([]byte(sigInput))); got != want {
		t.Errorf("COSY signature = %q, want %q", got, want)
	}
}

func TestBuildCosyHeadersRequiresIdentity(t *testing.T) {
	rawURL := ChatURL(testCreds.BaseURL)
	if _, err := buildCosyHeaders(nil, rawURL, Creds{AuthToken: "dt-x"}); err == nil {
		t.Error("expected error for empty user id")
	}
	if _, err := buildCosyHeaders(nil, rawURL, Creds{UserID: "u"}); err == nil {
		t.Error("expected error for empty auth token")
	}
}
