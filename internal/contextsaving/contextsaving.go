// Package contextsaving compresses re-sent tool output before dispatch through
// an optional, administrator-configured Headroom proxy. It never mutates the
// request on failure and reports what changed so the request log can carry a
// verified savings receipt.
package contextsaving

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"routenest/internal/config"
	"routenest/internal/tokenestimate"
)

// BypassParam is a transient params key set by ingress handlers when the client
// sends X-RouteNest-Context-Saver: off. It is always removed before dispatch.
const BypassParam = config.ContextSaverBypassParam

const maxCompressResponseBytes = 32 << 20

// Receipt is the auditable outcome of one compression attempt.
type Receipt struct {
	Engine               string   `json:"engine,omitempty"`
	Applied              bool     `json:"applied"`
	EstimatedInputTokens int64    `json:"estimatedInputTokens,omitempty"`
	BytesBefore          int64    `json:"bytesBefore,omitempty"`
	BytesAfter           int64    `json:"bytesAfter,omitempty"`
	EstimatedTokensSaved int64    `json:"estimatedTokensSaved,omitempty"`
	MessagesCompressed   int      `json:"messagesCompressed,omitempty"`
	Filters              []string `json:"filters,omitempty"`
	Skipped              string   `json:"skipped,omitempty"`
	Error                string   `json:"error,omitempty"`
}

// CompressParams compresses params["messages"] in place when the policy is
// enabled and Headroom accepts the payload. It is fail-open: any error leaves
// the original messages untouched.
func CompressParams(ctx context.Context, policy config.ContextSaver, model string, params map[string]any) Receipt {
	if policy.BypassRequested(params) {
		return Receipt{Skipped: "bypass"}
	}
	if !policy.Enabled {
		return Receipt{Skipped: "disabled"}
	}
	messages, ok := params["messages"].([]any)
	if !ok || len(messages) == 0 {
		return Receipt{Skipped: "no_messages"}
	}
	estimatedTokens := tokenestimate.Request(params)
	if estimatedTokens < policy.MinTokens {
		return Receipt{Skipped: "below_min_tokens", EstimatedInputTokens: int64(estimatedTokens)}
	}
	before, err := json.Marshal(messages)
	if err != nil {
		return Receipt{Skipped: "encode_failed", Error: "encode messages: " + err.Error()}
	}
	if policy.Engine == config.ContextSaverEngineHeadroom {
		receipt := compressHeadroom(ctx, policy, model, params, messages, before)
		receipt.EstimatedInputTokens = int64(estimatedTokens)
		return receipt
	}
	engine := "native"
	compressed, filters := compressNativeMessages(messages, policy.CompressUserMessages)
	if len(filters) == 0 {
		return Receipt{Engine: engine, EstimatedInputTokens: int64(estimatedTokens), BytesBefore: int64(len(before)), Skipped: "no_filter"}
	}
	after, err := json.Marshal(compressed)
	if err != nil {
		return Receipt{Engine: engine, EstimatedInputTokens: int64(estimatedTokens), BytesBefore: int64(len(before)), Filters: filters, Error: "encode compressed messages: " + err.Error()}
	}
	if len(after) >= len(before) {
		return Receipt{Engine: engine, EstimatedInputTokens: int64(estimatedTokens), BytesBefore: int64(len(before)), BytesAfter: int64(len(after)), Filters: filters, Skipped: "no_reduction"}
	}
	params["messages"] = compressed
	return Receipt{
		Engine:               engine,
		Applied:              true,
		EstimatedInputTokens: int64(estimatedTokens),
		BytesBefore:          int64(len(before)),
		BytesAfter:           int64(len(after)),
		EstimatedTokensSaved: int64(len(before)-len(after)) / 4,
		MessagesCompressed:   changedMessages(messages, compressed),
		Filters:              filters,
	}
}

// compressHeadroom keeps the external-proxy path available for deployments
// that opt into the heavier Headroom compressors.
func compressHeadroom(ctx context.Context, policy config.ContextSaver, model string, params map[string]any, messages []any, before []byte) Receipt {
	compressed, err := compressWithHeadroom(ctx, policy, model, messages)
	if err != nil {
		return Receipt{Engine: "headroom", BytesBefore: int64(len(before)), Error: err.Error()}
	}
	after, err := json.Marshal(compressed)
	if err != nil {
		return Receipt{Engine: "headroom", BytesBefore: int64(len(before)), Error: "encode compressed messages: " + err.Error()}
	}
	if len(after) >= len(before) {
		return Receipt{Engine: "headroom", BytesBefore: int64(len(before)), BytesAfter: int64(len(after)), Skipped: "no_reduction"}
	}
	params["messages"] = compressed
	return Receipt{
		Engine:               "headroom",
		Applied:              true,
		BytesBefore:          int64(len(before)),
		BytesAfter:           int64(len(after)),
		EstimatedTokensSaved: int64(len(before)-len(after)) / 4,
		MessagesCompressed:   changedMessages(messages, compressed),
	}
}

// HeadroomEndpoint resolves a configured base URL to the /v1/compress endpoint.
func HeadroomEndpoint(base string) (string, error) {
	raw := strings.TrimSpace(base)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid Headroom URL")
	}
	if u.User != nil {
		return "", fmt.Errorf("Headroom URL must not embed credentials")
	}
	path := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(path, "/v1/compress") {
		path += "/v1/compress"
	}
	u.Path = path
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

type headroomRequest struct {
	Messages []any          `json:"messages"`
	Model    string         `json:"model,omitempty"`
	Config   map[string]any `json:"config,omitempty"`
}

func compressWithHeadroom(ctx context.Context, policy config.ContextSaver, model string, messages []any) ([]any, error) {
	endpoint, err := HeadroomEndpoint(policy.URL)
	if err != nil {
		return nil, err
	}
	payload := headroomRequest{Messages: messages, Model: model}
	if policy.CompressUserMessages {
		payload.Config = map[string]any{"compress_user_messages": true}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}

	timeout := time.Duration(policy.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("proxy returned HTTP %d", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCompressResponseBytes)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if data, ok := raw["data"].(map[string]any); ok {
		raw = data
	}
	out, ok := raw["messages"].([]any)
	if !ok {
		return nil, fmt.Errorf("response missing messages[]")
	}
	if err := validateShape(messages, out); err != nil {
		return nil, err
	}
	return out, nil
}

// validateShape only accepts a same-length, same-role rewrite. A compressor
// that drops or reorders turns is changing conversation semantics, not saving
// tokens, so the original payload is kept.
func validateShape(before, after []any) error {
	if len(before) != len(after) {
		return fmt.Errorf("response changed message count (%d -> %d)", len(before), len(after))
	}
	for i := range before {
		b, _ := before[i].(map[string]any)
		a, ok := after[i].(map[string]any)
		if !ok {
			return fmt.Errorf("response message %d is not an object", i)
		}
		if beforeRole, _ := b["role"].(string); beforeRole != "" {
			if afterRole, _ := a["role"].(string); afterRole != beforeRole {
				return fmt.Errorf("response message %d changed role %q -> %q", i, beforeRole, afterRole)
			}
		}
	}
	return nil
}

func changedMessages(before, after []any) int {
	changed := 0
	for i := range before {
		b, _ := json.Marshal(before[i])
		a, _ := json.Marshal(after[i])
		if !bytes.Equal(b, a) {
			changed++
		}
	}
	return changed
}
