//go:build desktop

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strings"

	"routenest/internal/accounts"
	"routenest/internal/adminauth"
	"routenest/internal/clientconfig"
	"routenest/internal/routing"
)

type clientSetupKeyView struct {
	Ref    string `json:"ref"`
	Name   string `json:"name,omitempty"`
	Masked string `json:"masked"`
	Legacy bool   `json:"legacy,omitempty"`
}

func clientKeyRef(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "k_" + hex.EncodeToString(sum[:])
}

func maskClientKey(key string) string {
	value := []rune(key)
	if len(value) <= 8 {
		if len(value) <= 2 {
			return "••••"
		}
		return "••••" + string(value[len(value)-2:])
	}
	return string(value[:4]) + "••••••••" + string(value[len(value)-4:])
}

func knownClientKeyMatcher(keys []string) clientconfig.KeyMatcher {
	known := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		known[key] = struct{}{}
	}
	return func(candidate string) bool {
		_, ok := known[candidate]
		return ok
	}
}

func (runtime *desktopRuntime) authorizeClientSetup(ctx context.Context) error {
	credentials, err := runtime.liveDesktopCredentials(ctx)
	if err != nil {
		return err
	}
	if credentials.Token == "" || !credentials.Principal.HasPermission(adminauth.PermissionCredentialWrite) {
		return adminauth.ErrForbidden
	}
	return nil
}

func (runtime *desktopRuntime) clientGatewayBase() (string, error) {
	raw := strings.TrimSuffix(runtime.gatewayURL, "/v1")
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", clientconfig.ErrUnsupported
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

func (runtime *desktopRuntime) clientSetupStatus(ctx context.Context, _ map[string]any) (map[string]any, error) {
	ctx, done, err := runtime.beginDesktopOperation(ctx, true)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := runtime.authorizeClientSetup(ctx); err != nil {
		return nil, err
	}
	base, err := runtime.clientGatewayBase()
	if err != nil {
		return nil, err
	}
	keys, _, keyErr := accounts.ClientKeySnapshotWithNames()
	matcher := knownClientKeyMatcher(nil)
	if keyErr == nil {
		matcher = knownClientKeyMatcher(keys)
	}
	clients := append([]clientconfig.ClientStatus{
		clientconfig.DetectClaudeCode(clientconfig.DefaultEnvironment(), base, matcher),
	}, clientconfig.UnsupportedClients()...)
	return map[string]any{
		"clients": clients, "gatewayBase": base, "keyStoreAvailable": keyErr == nil,
	}, nil
}

func (runtime *desktopRuntime) clientSetupKeys(ctx context.Context, _ map[string]any) (map[string]any, error) {
	ctx, done, err := runtime.beginDesktopOperation(ctx, true)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := runtime.authorizeClientSetup(ctx); err != nil {
		return nil, err
	}
	keys, names, err := accounts.ClientKeySnapshotWithNames()
	if err != nil {
		return nil, clientconfig.ErrKeyStoreUnavailable
	}
	views := make([]clientSetupKeyView, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		ref := clientKeyRef(key)
		if seen[ref] {
			continue
		}
		seen[ref] = true
		name := names[key]
		views = append(views, clientSetupKeyView{
			Ref: ref, Name: name, Masked: maskClientKey(key), Legacy: name == "",
		})
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Legacy != views[j].Legacy {
			return !views[i].Legacy
		}
		if views[i].Name != views[j].Name {
			return views[i].Name < views[j].Name
		}
		return views[i].Ref < views[j].Ref
	})
	return map[string]any{"keys": views}, nil
}

func (runtime *desktopRuntime) clientSetupTarget(request map[string]any) (clientconfig.Target, error) {
	if desktopString(request, "client") != clientconfig.ClaudeCodeID {
		return clientconfig.Target{}, clientconfig.ErrUnsupported
	}
	model := desktopString(request, "model")
	if !clientModelAvailable(model) {
		return clientconfig.Target{}, clientconfig.ErrModelUnavailable
	}
	keyRef := desktopString(request, "keyRef")
	key, err := resolveClientKeyRef(keyRef)
	if err != nil {
		return clientconfig.Target{}, err
	}
	base, err := runtime.clientGatewayBase()
	if err != nil {
		return clientconfig.Target{}, err
	}
	return clientconfig.Target{GatewayBaseURL: base, Model: model, Key: key, KeyRef: keyRef}, nil
}

func clientModelAvailable(model string) bool {
	if strings.TrimSpace(model) == "" {
		return false
	}
	for _, candidate := range routing.AllModels() {
		if candidate.ID == model && !candidate.Disabled {
			return true
		}
	}
	return false
}

func resolveClientKeyRef(ref string) (string, error) {
	if ref == "" {
		return "", clientconfig.ErrKeyUnavailable
	}
	keys, _, err := accounts.ClientKeySnapshotWithNames()
	if err != nil {
		return "", clientconfig.ErrKeyStoreUnavailable
	}
	for _, key := range keys {
		if clientKeyRef(key) == ref {
			return key, nil
		}
	}
	return "", clientconfig.ErrKeyUnavailable
}

func (runtime *desktopRuntime) previewClientSetup(ctx context.Context, request map[string]any) (map[string]any, error) {
	ctx, done, err := runtime.beginDesktopOperation(ctx, true)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := runtime.authorizeClientSetup(ctx); err != nil {
		return nil, err
	}
	target, err := runtime.clientSetupTarget(request)
	if err != nil {
		return nil, err
	}
	plan, err := clientconfig.PlanClaudeCode(clientconfig.DefaultEnvironment(), target)
	if err != nil {
		return nil, err
	}
	return map[string]any{"plan": plan}, nil
}

func (runtime *desktopRuntime) applyClientSetup(ctx context.Context, request map[string]any) (map[string]any, error) {
	ctx, done, err := runtime.beginDesktopOperation(ctx, true)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := runtime.authorizeClientSetup(ctx); err != nil {
		return nil, err
	}
	confirmed, _ := request["confirm"].(bool)
	if !confirmed {
		return nil, errDesktopConfirmationRequired
	}
	planHash := desktopString(request, "planHash")
	if planHash == "" {
		return nil, errDesktopConfirmationRequired
	}
	target, err := runtime.clientSetupTarget(request)
	if err != nil {
		return nil, err
	}
	result, err := clientconfig.ApplyClaudeCode(clientconfig.DefaultEnvironment(), target, planHash)
	if err != nil {
		return nil, err
	}
	return map[string]any{"result": result}, nil
}

func (bridge *DesktopSetupBridge) ClientSetupStatus() (map[string]any, error) {
	return bridge.invoke("client-setup-status", nil)
}

func (bridge *DesktopSetupBridge) ClientSetupKeys() (map[string]any, error) {
	return bridge.invoke("client-setup-keys", nil)
}

func (bridge *DesktopSetupBridge) PreviewClientSetup(request map[string]any) (map[string]any, error) {
	if err := desktopRequestFields(request, []string{"client", "model", "keyRef"}, nil); err != nil {
		return nil, err
	}
	return bridge.invoke("client-setup-preview", request)
}

func (bridge *DesktopSetupBridge) ApplyClientSetup(request map[string]any) (map[string]any, error) {
	if err := desktopRequestFields(request, []string{"client", "model", "keyRef", "planHash"}, []string{"confirm"}); err != nil {
		return nil, err
	}
	if confirmed, _ := request["confirm"].(bool); !confirmed {
		return nil, errDesktopConfirmationRequired
	}
	return bridge.invoke("client-setup-apply", request)
}
