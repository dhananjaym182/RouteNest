//go:build desktop

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routenest/internal/accounts"
	"routenest/internal/admin"
	"routenest/internal/clientconfig"
	"routenest/internal/domain"
	"routenest/internal/models"
	"routenest/internal/routing"
)

func decodeClientSetup[T any](t *testing.T, value any) T {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func desktopClientSetupModel(t *testing.T) string {
	t.Helper()
	for _, model := range routing.AllModels() {
		if model.ID != "" && !model.Disabled {
			return model.ID
		}
	}
	model := domain.Model{ID: "desktop-client-setup-model", Source: "remote", Status: "active"}
	models.Add(model)
	if !clientModelAvailable(model.ID) {
		t.Fatal("could not prepare an enabled model for desktop client setup")
	}
	return model.ID
}

func TestDesktopClientSetupBridgeRejectsArbitraryFieldsAndUnconfirmedApply(t *testing.T) {
	bridge := newDesktopSetupBridge(desktopSetupState{Mode: "ready"}, nil)
	bridge.setOperation("client-setup-preview", func(context.Context, map[string]any) (map[string]any, error) {
		return map[string]any{"plan": map[string]any{"planHash": "hash"}}, nil
	})
	for _, request := range []map[string]any{
		{"client": "claude-code", "model": "m", "keyRef": "r", "path": "/etc/passwd"},
		{"client": 1, "model": "m", "keyRef": "r"},
		{"client": "claude-code", "model": "m", "keyRef": "r", "configPath": "/tmp/x"},
	} {
		if _, err := bridge.PreviewClientSetup(request); err == nil {
			t.Fatalf("preview accepted arbitrary request %#v", request)
		}
	}
	if _, err := bridge.PreviewClientSetup(map[string]any{"client": "claude-code", "model": "m", "keyRef": "r"}); err != nil {
		t.Fatal(err)
	}
	bridge.setOperation("client-setup-apply", func(context.Context, map[string]any) (map[string]any, error) {
		return map[string]any{"result": map[string]any{"verified": true}}, nil
	})
	for _, request := range []map[string]any{
		{"client": "claude-code", "model": "m", "keyRef": "r", "planHash": "hash"},
		{"client": "claude-code", "model": "m", "keyRef": "r", "planHash": "hash", "confirm": "true"},
		{"client": "claude-code", "model": "m", "keyRef": "r", "planHash": "hash", "confirm": true, "path": "/tmp/x"},
	} {
		if _, err := bridge.ApplyClientSetup(request); err == nil {
			t.Fatalf("apply accepted unconfirmed or arbitrary request %#v", request)
		}
	}
	if _, err := bridge.ApplyClientSetup(map[string]any{
		"client": "claude-code", "model": "m", "keyRef": "r", "planHash": "hash", "confirm": true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopClientSetupRequiresTrustedWindow(t *testing.T) {
	runtime := &desktopRuntime{}
	runtime.bridge = runtime.newBridge(desktopSetupState{Mode: "ready"}, nil)
	if _, err := runtime.bridge.ClientSetupStatus(); err == nil {
		t.Fatal("client setup ran before the embedded window started")
	}
	if _, err := runtime.bridge.ClientSetupKeys(); err == nil {
		t.Fatal("client setup keys were readable before the embedded window started")
	}
}

func TestDesktopClientSetupHasNoRemoteAdminRoute(t *testing.T) {
	for _, policy := range admin.AdminRoutePolicies() {
		if strings.Contains(policy.Path, "client-setup") || strings.Contains(policy.Path, "client_setup") {
			t.Fatalf("client setup is exposed as a remote admin route: %s %s", policy.Method, policy.Path)
		}
	}
}

func TestDesktopClientSetupAppliesClaudeCodeWithAuthorization(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	original := `{"permissions":{"allow":["Bash(ls)"]},"env":{"KEEP":"1"}}`
	if err := os.WriteFile(settingsPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	runtime, _, _ := desktopSessionRuntime(t, false)
	model := desktopClientSetupModel(t)
	key, err := accounts.GenerateClientKey("desktop setup")
	if err != nil {
		t.Fatal(err)
	}
	keysBefore, err := accounts.ClientKeySnapshot()
	if err != nil {
		t.Fatal(err)
	}

	status, err := runtime.bridge.ClientSetupStatus()
	if err != nil {
		t.Fatal(err)
	}
	encodedStatus, _ := json.Marshal(status)
	if strings.Contains(string(encodedStatus), key) {
		t.Fatal("client setup status exposed the key")
	}
	statusView := decodeClientSetup[struct {
		Clients           []clientconfig.ClientStatus `json:"clients"`
		KeyStoreAvailable bool                        `json:"keyStoreAvailable"`
	}](t, status)
	if len(statusView.Clients) != 3 || !statusView.KeyStoreAvailable {
		t.Fatalf("status = %#v", status)
	}
	claude := statusView.Clients[0]
	if claude.ID != "claude-code" || !claude.Installed || claude.Status != "installed" {
		t.Fatalf("claude status = %+v", claude)
	}

	keyList, err := runtime.bridge.ClientSetupKeys()
	if err != nil {
		t.Fatal(err)
	}
	encodedKeys, _ := json.Marshal(keyList)
	if strings.Contains(string(encodedKeys), key) {
		t.Fatal("client setup key list exposed the key")
	}
	keyView := decodeClientSetup[struct {
		Keys []clientSetupKeyView `json:"keys"`
	}](t, keyList)
	if len(keyView.Keys) != 1 {
		t.Fatalf("key views = %#v", keyList)
	}
	view := keyView.Keys[0]
	ref := view.Ref
	if ref == "" || view.Name != "desktop setup" {
		t.Fatalf("key view = %+v", view)
	}

	preview, err := runtime.bridge.PreviewClientSetup(map[string]any{
		"client": "claude-code", "model": model, "keyRef": ref,
	})
	if err != nil {
		t.Fatal(err)
	}
	plan := decodeClientSetup[clientconfig.Plan](t, preview["plan"])
	planHash := plan.PlanHash
	encodedPlan, _ := json.Marshal(plan)
	if planHash == "" || strings.Contains(string(encodedPlan), key) {
		t.Fatalf("preview leaked or missed plan hash: %s", encodedPlan)
	}

	result, err := runtime.bridge.ApplyClientSetup(map[string]any{
		"client": "claude-code", "model": model, "keyRef": ref, "planHash": planHash, "confirm": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	encodedResult, _ := json.Marshal(result)
	if strings.Contains(string(encodedResult), key) {
		t.Fatal("apply result exposed the key")
	}
	applied := decodeClientSetup[clientconfig.Result](t, result["result"])
	if !applied.Applied || !applied.Verified || applied.AlreadyConfigured {
		t.Fatalf("apply result = %+v", applied)
	}
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), key) || !strings.Contains(string(data), model) || !strings.Contains(string(data), "KEEP") {
		t.Fatalf("settings file = %s", data)
	}

	keysAfter, err := accounts.ClientKeySnapshot()
	if err != nil || len(keysAfter) != len(keysBefore) {
		t.Fatalf("setup created or removed keys: before=%v after=%v err=%v", keysBefore, keysAfter, err)
	}

	secondPreview, err := runtime.bridge.PreviewClientSetup(map[string]any{
		"client": "claude-code", "model": model, "keyRef": ref,
	})
	if err != nil {
		t.Fatal(err)
	}
	secondPlan := decodeClientSetup[clientconfig.Plan](t, secondPreview["plan"])
	if !secondPlan.AlreadyConfigured {
		t.Fatalf("second preview = %+v", secondPlan)
	}
	second, err := runtime.bridge.ApplyClientSetup(map[string]any{
		"client": "claude-code", "model": model, "keyRef": ref,
		"planHash": secondPlan.PlanHash, "confirm": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	secondResult := decodeClientSetup[clientconfig.Result](t, second["result"])
	if !secondResult.Verified || !secondResult.AlreadyConfigured || secondResult.Applied {
		t.Fatalf("second apply = %+v", secondResult)
	}

	credentials, err := runtime.console.Credentials(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	create := desktopBridgeRequest(t, runtime, http.MethodPost, "/admin/api/auth/users",
		`{"username":"setup-viewer","password":"SetupViewer8!","roles":["viewer"]}`, credentials.CSRFToken)
	if create["status"] != http.StatusCreated {
		t.Fatalf("create viewer = %#v", create)
	}
	desktopPasswordLogin(t, runtime, "setup-viewer", "SetupViewer8!", false)
	if _, err := runtime.bridge.ClientSetupStatus(); err == nil {
		t.Fatal("viewer without credential.write configured a local client")
	}
}
