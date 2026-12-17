package deviceflow

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"routenest/internal/platform"
)

const appVersion = "1.0.0"

// DeviceVars builds the identity placeholders shared by auth, catalogue and
// inference headers. Empty values are omitted by ExpandHeaders.
func DeviceVars(deviceID string) map[string]string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		name = "unknown"
	}
	return map[string]string{
		"$deviceId":    deviceID,
		"$appVersion":  appVersion,
		"$deviceName":  name,
		"$deviceModel": runtime.GOOS + " " + runtime.GOARCH,
	}
}

// ExpandHeaders resolves the supported $placeholders and generates fresh
// request/conversation ids. Unknown placeholders are left untouched.
func ExpandHeaders(template map[string]string, extra map[string]string) map[string]string {
	if len(template) == 0 {
		return nil
	}
	requestID, _ := NewUUIDv4()
	conversationID, _ := NewUUIDv4()
	vars := map[string]string{
		"$requestId":      requestID,
		"$conversationId": conversationID,
	}
	for k, v := range extra {
		vars[k] = v
	}
	out := make(map[string]string, len(template))
	for key, value := range template {
		for name, replacement := range vars {
			value = strings.ReplaceAll(value, name, replacement)
		}
		if strings.TrimSpace(value) != "" {
			out[key] = value
		}
	}
	return out
}

// TokenIdentity reads the unverified subject and email claims from a JWT-shaped
// access token. It is used only to deduplicate re-login attempts, never to
// authenticate the token.
func TokenIdentity(token string) (subject, email string) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ""
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return "", ""
	}
	for _, key := range []string{"sub", "user_id", "userId", "uid", "account_id"} {
		if value, ok := claims[key].(string); ok && value != "" {
			subject = value
			break
		}
	}
	for _, key := range []string{"email", "preferred_username"} {
		if value, ok := claims[key].(string); ok && strings.Contains(value, "@") {
			email = value
			break
		}
	}
	return subject, email
}

// TokenClaimValue reads a string claim from a JWT-shaped access token. It never
// verifies the signature; use it only to fill identity headers already covered
// by the token itself. Opaque tokens simply yield "".
func TokenClaimValue(token string, keys ...string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	for _, key := range keys {
		if value, ok := claims[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

// RequestHeaderVars builds the substitutions for provider catalogue/inference
// headers. The caller may add fields such as $machineId.
func RequestHeaderVars(spec Spec, deviceID string, metadata map[string]string) map[string]string {
	vars := DeviceVars(deviceID)
	vars["$userAgent"] = spec.UserAgent
	if host := ""; spec.StateURL != "" {
		if u, err := url.Parse(spec.StateURL); err == nil {
			host = u.Host
		}
		vars["$host"] = host
	}
	for key, value := range metadata {
		// Expose account identity fields (userId, enterpriseId, domain, ...)
		// so provider request-header templates can bind them.
		vars["$"+key] = value
		if key == "deviceId" && deviceID == "" {
			vars["$deviceId"] = value
		}
	}
	if spec.Platform == "workbuddy" && vars["$domain"] == "" && vars["$host"] != "" {
		vars["$domain"] = vars["$host"]
	}
	return vars
}

func authHeaderVars(spec Spec, deviceID, refreshToken string) map[string]string {
	vars := RequestHeaderVars(spec, deviceID, nil)
	vars["$refreshToken"] = refreshToken
	return vars
}

func applyHeaderMap(dst http.Header, template map[string]string, vars map[string]string) {
	for key, value := range ExpandHeaders(template, vars) {
		dst.Set(key, value)
	}
}

// JSONPathString resolves a dotted path (with numeric array indexes) in a
// decoded JSON object, returning "" when the path is missing or not a string.
func JSONPathString(body map[string]any, path string) string {
	var cur any = body
	for _, seg := range strings.Split(path, ".") {
		if seg == "" {
			continue
		}
		if m, ok := cur.(map[string]any); ok {
			cur = m[seg]
			continue
		}
		if arr, ok := cur.([]any); ok {
			var idx int
			if _, err := fmt.Sscanf(seg, "%d", &idx); err == nil && idx >= 0 && idx < len(arr) {
				cur = arr[idx]
				continue
			}
		}
		return ""
	}
	if s, ok := cur.(string); ok {
		return s
	}
	return ""
}

// NewUUIDv4 generates a RFC 4122 v4 UUID (qoder nonce / machine_id shape).
func NewUUIDv4() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// NewPKCE returns an S256 verifier/challenge pair (RFC 7636).
func NewPKCE() (verifier, challenge string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	return verifier, pkceChallenge(verifier), nil
}

func NewQoderPKCE() (verifier, challenge string, err error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"
	b := make([]byte, 64)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	out := make([]byte, len(b))
	for i, value := range b {
		out[i] = alphabet[int(value)%len(alphabet)]
	}
	verifier = string(out)
	return verifier, pkceChallenge(verifier), nil
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// StatePollHeaders returns the fixed CodeBuddy-family request headers. X-Domain
// comes from the StateURL host; the rest mirror the upstream CLI constants.
func StatePollHeaders(spec Spec, isPoll bool) map[string]string {
	host := ""
	if u, e := url.Parse(spec.StateURL); e == nil {
		host = u.Host
	}
	h := map[string]string{
		"Accept":             "application/json",
		"User-Agent":         spec.UserAgent,
		"X-Requested-With":   "XMLHttpRequest",
		"X-Domain":           host,
		"X-No-Authorization": "true",
		"X-No-User-Id":       "true",
		"X-Product":          "SaaS",
	}
	if isPoll {
		h["X-No-Enterprise-Id"] = "true"
		h["X-No-Department-Info"] = "true"
	} else {
		h["Content-Type"] = "application/json"
	}
	return h
}

// QoderExpiryMs interprets Qoder device-token expiry: absolute seconds or
// milliseconds, RFC3339, or expires_in milliseconds. Missing expiry defaults
// to 30 days.
func QoderExpiryMs(data map[string]any) int64 {
	if ms := qoderAbsoluteExpiryMs(data); ms > 0 {
		return ms
	}
	if n, ok := data["expires_in"].(float64); ok && n > 0 {
		return time.Now().Add(time.Duration(n) * time.Millisecond).UnixMilli()
	}
	return time.Now().Add(30 * 24 * time.Hour).UnixMilli()
}

func qoderAbsoluteExpiryMs(data map[string]any) int64 {
	for _, key := range []string{"expires_at", "expiresAt", "expire_time", "expireTime"} {
		switch value := data[key].(type) {
		case float64:
			if ms := EpochToMs(int64(value)); ms > 0 {
				return ms
			}
		case string:
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				if ms := EpochToMs(n); ms > 0 {
					return ms
				}
			} else if timestamp, err := time.Parse(time.RFC3339, value); err == nil {
				return timestamp.UnixMilli()
			}
		}
	}
	return 0
}

// EpochToMs normalizes a unix timestamp in seconds or milliseconds to ms.
func EpochToMs(n int64) int64 {
	if n <= 0 {
		return 0
	}
	if n < 1_000_000_000_000 {
		return n * 1000
	}
	return n
}

// htmlBlockedError reports an HTML page where JSON was expected — typically a
// 405 SPA error page from a blocked/moved endpoint — with actionable hints.
func htmlBlockedError(resp *http.Response, body []byte) error {
	snippet := strings.ToLower(strings.TrimSpace(string(body)))
	if !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html") && !strings.HasPrefix(snippet, "<") {
		return nil
	}
	return fmt.Errorf("upstream returned an HTML page (HTTP %d) instead of JSON — the login endpoint is likely blocked locally (hosts-file sinkhole / DNS) or has moved upstream; configure an egress proxy in Settings or use Token import", resp.StatusCode)
}

// decodeJSONBody parses an upstream auth response. On non-200 or unparseable
// bodies it returns an actionable error: HTML bodies get the blocked-endpoint
// hint, everything else keeps the status + body snippet.
func decodeJSONBody(op string, resp *http.Response, body []byte) (map[string]any, error) {
	if resp.StatusCode == http.StatusOK {
		var data map[string]any
		if err := json.Unmarshal(body, &data); err == nil {
			return data, nil
		}
		if htmlErr := htmlBlockedError(resp, body); htmlErr != nil {
			return nil, fmt.Errorf("%s decode: %v", op, htmlErr)
		}
		return nil, fmt.Errorf("%s decode: unexpected JSON payload", op)
	}
	if htmlErr := htmlBlockedError(resp, body); htmlErr != nil {
		return nil, fmt.Errorf("%s failed: %v", op, htmlErr)
	}
	return nil, fmt.Errorf("%s failed: %d %s", op, resp.StatusCode, platform.Truncate(strings.TrimSpace(string(body)), 200))
}

// dialHintError flags dial/lookup failures that point at local name resolution
// (e.g. a hosts-file 0.0.0.1 sinkhole) instead of leaving the raw Go error.
func dialHintError(op string, err error) error {
	msg := err.Error()
	if strings.Contains(msg, "dial tcp 0.0.0.1:") || strings.Contains(msg, "no such host") || strings.Contains(msg, "server misbehaving") {
		return fmt.Errorf("%s failed: %v — domain did not resolve (check /etc/hosts or Windows hosts for a block entry) or is unreachable without a proxy; configure the egress proxy in Settings to route this request", op, err)
	}
	return fmt.Errorf("%s failed: %v", op, err)
}
