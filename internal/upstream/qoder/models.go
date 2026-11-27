package qoder

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// catalogTTL keeps one live catalog for an hour per credential revision.
const catalogTTL = time.Hour

// catalogEntry is one raw entry from /algo/api/v2/model/list. The raw JSON is
// preserved verbatim because it is sent back as `model_config` on every chat
// request — reconstructing it from parsed fields risks dropping keys the
// upstream uses to pick the model.
type catalogEntry struct {
	key             string
	raw             json.RawMessage
	enable          bool
	isReasoning     bool
	maxOutputTokens int
}

// catalog is the cached result of one model-list fetch.
type catalog struct {
	expiresAt time.Time
	entries   []catalogEntry
	byKey     map[string]int
}

func (c *catalog) lookup(key string) (catalogEntry, bool) {
	if c == nil {
		return catalogEntry{}, false
	}
	idx, ok := c.byKey[key]
	if !ok {
		return catalogEntry{}, false
	}
	return c.entries[idx], true
}

// catalogCall coalesces concurrent misses for the same credential into one
// upstream request.
type catalogCall struct {
	done chan struct{}
	cat  *catalog
	err  error
}

var (
	catalogMu       sync.Mutex
	catalogCache    = map[string]*catalog{}
	catalogInflight = map[string]*catalogCall{}
)

// InvalidateCatalog drops the cached catalogs for a (baseURL, userID) pair, so
// the next Models/Chat call re-fetches. Callers use it after re-authenticating
// or when a model_config is missing.
func InvalidateCatalog(baseURL, userID string) {
	prefix := strings.TrimRight(baseURL, "/") + "\x00" + userID + "\x00"
	catalogMu.Lock()
	for key := range catalogCache {
		if strings.HasPrefix(key, prefix) {
			delete(catalogCache, key)
		}
	}
	catalogMu.Unlock()
}

func InvalidateUserCatalogs(userID string) {
	catalogMu.Lock()
	for key := range catalogCache {
		parts := strings.SplitN(key, "\x00", 3)
		if len(parts) == 3 && parts[1] == userID {
			delete(catalogCache, key)
		}
	}
	catalogMu.Unlock()
}

func catalogCacheKey(baseURL, userID, authToken string) string {
	fingerprint := sha256.Sum256([]byte(authToken))
	return fmt.Sprintf("%s\x00%s\x00%x", strings.TrimRight(baseURL, "/"), userID, fingerprint)
}

// Models returns the live, account-visible model catalog for a credential.
// Entries explicitly marked enable:false remain cached for historical chat
// replay but are not advertised as models the connected account currently offers.
func Models(ctx context.Context, hc *http.Client, creds Creds) ([]string, error) {
	cat, err := loadCatalog(ctx, hc, creds, false)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(cat.entries))
	for _, e := range cat.entries {
		if e.enable {
			keys = append(keys, e.key)
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("qoder model list: this account catalog contains no enabled models")
	}
	return keys, nil
}

// loadCatalog returns the cached catalog, fetching it when missing/expired.
// Concurrent misses for the same credential share one upstream call. A
// force=true call bypasses the cache and performs its own fetch (used when a
// requested model was not present in the cached catalog).
func loadCatalog(ctx context.Context, hc *http.Client, creds Creds, force bool) (*catalog, error) {
	if creds.UserID == "" || creds.AuthToken == "" {
		return nil, fmt.Errorf("qoder: credential is missing userId or accessToken")
	}
	key := catalogCacheKey(creds.BaseURL, creds.UserID, creds.AuthToken)

	catalogMu.Lock()
	if !force {
		if cat := catalogCache[key]; cat != nil && time.Now().Before(cat.expiresAt) {
			catalogMu.Unlock()
			return cat, nil
		}
		if call := catalogInflight[key]; call != nil {
			catalogMu.Unlock()
			select {
			case <-call.done:
				return call.cat, call.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	call := &catalogCall{done: make(chan struct{})}
	catalogInflight[key] = call
	catalogMu.Unlock()

	cat, err := fetchCatalog(ctx, hc, creds)

	catalogMu.Lock()
	call.cat, call.err = cat, err
	if err == nil {
		catalogCache[key] = cat
	}
	if catalogInflight[key] == call {
		delete(catalogInflight, key)
	}
	catalogMu.Unlock()
	close(call.done)
	return cat, err
}

// fetchCatalog performs the COSY-signed GET. Qoder's CLI signs and sends the
// encoded form of an empty JSON object; a bodyless GET receives a degraded list.
func fetchCatalog(ctx context.Context, hc *http.Client, creds Creds) (*catalog, error) {
	if hc == nil {
		hc = http.DefaultClient
	}
	endpoint := ModelListURL(creds.BaseURL)
	encodedBody := encodeBody([]byte("{}"))
	headers, err := buildCosyHeaders([]byte(encodedBody), endpoint, creds)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, strings.NewReader(encodedBody))
	if err != nil {
		return nil, fmt.Errorf("qoder model list: build request: %w", err)
	}
	for k, vs := range headers {
		req.Header[k] = vs
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	// gzip would invalidate the body signature; force identity.
	req.Header.Set("Accept-Encoding", "identity")

	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("qoder model list: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return nil, fmt.Errorf("qoder model list: HTTP %d %s", resp.StatusCode, truncate(strings.TrimSpace(string(snippet)), 200))
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("qoder model list: read: %w", err)
	}
	var payload struct {
		App  []json.RawMessage `json:"app"`
		Chat []json.RawMessage `json:"chat"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("qoder model list: decode: %w", err)
	}
	if payload.App == nil && payload.Chat == nil {
		var envelope struct {
			Body json.RawMessage `json:"body"`
		}
		if json.Unmarshal(body, &envelope) == nil && len(envelope.Body) > 0 {
			inner := envelope.Body
			var encoded string
			if json.Unmarshal(inner, &encoded) == nil {
				inner = []byte(encoded)
			}
			_ = json.Unmarshal(inner, &payload)
		}
	}
	if payload.App == nil && payload.Chat == nil {
		return nil, fmt.Errorf("qoder model list: unexpected response shape %q", truncate(string(body), 120))
	}
	entries := make([]json.RawMessage, 0, len(payload.Chat)+len(payload.App))
	entries = append(entries, payload.Chat...)
	entries = append(entries, payload.App...)

	cat := &catalog{
		expiresAt: time.Now().Add(catalogTTL),
		byKey:     make(map[string]int, len(entries)),
	}
	for _, raw := range entries {
		var meta struct {
			Key             string `json:"key"`
			Enable          any    `json:"enable"`
			IsReasoning     bool   `json:"is_reasoning"`
			MaxOutputTokens any    `json:"max_output_tokens"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			continue
		}
		if meta.Key == "" {
			continue
		}
		maxOut := 0
		if n, ok := numberToInt(meta.MaxOutputTokens); ok && n > 0 {
			maxOut = n
		}
		if _, dup := cat.byKey[meta.Key]; dup {
			continue
		}
		cat.byKey[meta.Key] = len(cat.entries)
		cat.entries = append(cat.entries, catalogEntry{
			key:             meta.Key,
			raw:             append(json.RawMessage(nil), raw...),
			enable:          modelEnabled(meta.Enable),
			isReasoning:     meta.IsReasoning,
			maxOutputTokens: maxOut,
		})
	}
	return cat, nil
}

func modelEnabled(value any) bool {
	switch enabled := value.(type) {
	case nil:
		return true
	case bool:
		return enabled
	case float64:
		return enabled != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(enabled)) {
		case "false", "0", "off", "disabled":
			return false
		default:
			return true
		}
	default:
		return true
	}
}

// modelConfigFor resolves the raw model_config block for modelKey. A missing
// entry triggers exactly one forced refresh: Qoder silently downgrades the
// model when the wrong block is sent, so a final miss is a hard error.
func modelConfigFor(ctx context.Context, hc *http.Client, creds Creds, modelKey string) (catalogEntry, error) {
	firstErr := error(nil)
	if cat, err := loadCatalog(ctx, hc, creds, false); err != nil {
		firstErr = err
	} else if entry, ok := cat.lookup(modelKey); ok {
		return entry, nil
	}

	refreshed, refreshErr := loadCatalog(ctx, hc, creds, true)
	if refreshErr == nil {
		if entry, ok := refreshed.lookup(modelKey); ok {
			return entry, nil
		}
	}
	if refreshErr != nil {
		return catalogEntry{}, fmt.Errorf("qoder: model_config for %q is unavailable: the model catalog could not supply a model_config (refresh failed: %w)", modelKey, refreshErr)
	}
	if firstErr != nil {
		return catalogEntry{}, fmt.Errorf("qoder: model_config for %q is unavailable: the model catalog could not supply a model_config (%w)", modelKey, firstErr)
	}
	return catalogEntry{}, fmt.Errorf("qoder: model_config for %q is unavailable: the model catalog could not supply a model_config (the model may not be offered to this account)", modelKey)
}
