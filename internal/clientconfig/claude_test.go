package clientconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testGateway = "http://127.0.0.1:3457"

func testEnvironment(t *testing.T) Environment {
	t.Helper()
	// Simulate the host platform: a Linux fixture cannot be created faithfully
	// on Windows (no executable bits, no POSIX modes) and vice versa.
	env := Environment{GOOS: runtime.GOOS, Home: t.TempDir()}
	bin := filepath.Join(env.Home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return env
}

func testSettingsPath(t *testing.T, env Environment) string {
	t.Helper()
	path, err := ClaudeConfigPath(env)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func writeTestSettings(t *testing.T, env Environment, body string) string {
	t.Helper()
	path := testSettingsPath(t, env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readJSONMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestDetectClaudeCodeNeedsExecutableNotJustConfiguration(t *testing.T) {
	env := testEnvironment(t)
	writeTestSettings(t, env, `{"env":{}}`)
	os.Remove(filepath.Join(env.Home, ".local", "bin", "claude"))

	status := DetectClaudeCode(env, testGateway, nil)
	if status.Installed || status.Status != "not_installed" || !status.ConfigExists {
		t.Fatalf("config-only detection = %+v", status)
	}
	if status.Supported != true || status.AutomaticSetup != true {
		t.Fatalf("Claude Code support flags = %+v", status)
	}
}

func TestDetectClaudeCodeStates(t *testing.T) {
	env := testEnvironment(t)
	known := func(key string) bool { return key == "cline_known" }
	cases := []struct {
		name   string
		body   string
		status string
		detail string
	}{
		{name: "connected", body: `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3457","ANTHROPIC_AUTH_TOKEN":"cline_known"}}`, status: "connected", detail: "connected"},
		{name: "unknown key", body: `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3457","ANTHROPIC_AUTH_TOKEN":"cline_other"}}`, status: "installed", detail: "key_not_recognized"},
		{name: "no key", body: `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3457"}}`, status: "installed", detail: "missing_key"},
		{name: "other provider", body: `{"env":{"ANTHROPIC_BASE_URL":"https://api.example.test"}}`, status: "other_provider", detail: "other_provider"},
		{name: "v1 endpoint", body: `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3457/v1"}}`, status: "installed", detail: "endpoint_v1"},
		{name: "not configured", body: `{}`, status: "installed", detail: "not_configured"},
		{name: "invalid json", body: `{`, status: "invalid_configuration", detail: "invalid_json"},
		{name: "invalid env", body: `{"env":[]}`, status: "invalid_configuration", detail: "invalid_environment_block"},
		{name: "invalid model", body: `{"model":42}`, status: "invalid_configuration", detail: "invalid_configuration"},
		{name: "invalid env value", body: `{"env":{"ANTHROPIC_BASE_URL":42}}`, status: "invalid_configuration", detail: "invalid_configuration"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeTestSettings(t, env, tc.body)
			status := DetectClaudeCode(env, testGateway, known)
			if status.Status != tc.status || status.Detail != tc.detail || !status.Installed {
				t.Fatalf("detection = %+v, want %s/%s", status, tc.status, tc.detail)
			}
		})
	}
}

func TestDetectRejectsSymlinkedSettings(t *testing.T) {
	env := testEnvironment(t)
	target := filepath.Join(env.Home, "real-settings.json")
	if err := os.WriteFile(target, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	path := testSettingsPath(t, env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	status := DetectClaudeCode(env, testGateway, nil)
	if status.Status != "unsupported" || status.AutomaticSetup || status.Detail != "symlink_configuration" {
		t.Fatalf("symlink detection = %+v", status)
	}
}

func TestPlanPreservesUnrelatedSettingsAndWritesVerifiedFile(t *testing.T) {
	env := testEnvironment(t)
	original := `{
  "$schema": "https://json.schemastore.org/claude-code-settings.json",
  "permissions": {"allow": ["Bash(npm test *)"], "deny": ["Read(./.env)"]},
  "model": "old-model",
  "env": {
    "KEEP_ME": "yes",
    "ANTHROPIC_BASE_URL": "https://api.example.test",
    "ANTHROPIC_API_KEY": "cline_old",
    "ANTHROPIC_MODEL": "old-env-model"
  }
}`
	path := writeTestSettings(t, env, original)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	target := Target{GatewayBaseURL: testGateway + "/", Model: "provider/model-a", Key: "cline_secret_value", KeyRef: "ref-1"}

	plan, err := PlanClaudeCode(env, target)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.WillModify || plan.WillCreate || !plan.WillBackup || plan.AlreadyConfigured {
		t.Fatalf("plan flags = %+v", plan)
	}
	if !containsChange(plan.Changes, "env.ANTHROPIC_BASE_URL", "set") ||
		!containsChange(plan.Changes, "env.ANTHROPIC_AUTH_TOKEN", "set") ||
		!containsChange(plan.Changes, "env.ANTHROPIC_API_KEY", "remove") ||
		!containsChange(plan.Changes, "model", "set") ||
		!containsChange(plan.Changes, "env.ANTHROPIC_MODEL", "set") {
		t.Fatalf("missing changes: %+v", plan.Changes)
	}
	encoded, _ := json.Marshal(plan)
	if strings.Contains(string(encoded), target.Key) {
		t.Fatal("plan exposed the client key")
	}

	result, err := ApplyClaudeCode(env, target, plan.PlanHash)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied || !result.Verified || result.BackupPath == "" {
		t.Fatalf("result = %+v", result)
	}
	root := readJSONMap(t, path)
	if root["model"] != target.Model {
		t.Fatalf("model = %v", root["model"])
	}
	permissions, _ := json.Marshal(root["permissions"])
	if string(permissions) != `{"allow":["Bash(npm test *)"],"deny":["Read(./.env)"]}` {
		t.Fatalf("permissions changed: %s", permissions)
	}
	envMap := root["env"].(map[string]any)
	if envMap["KEEP_ME"] != "yes" || envMap["ANTHROPIC_BASE_URL"] != testGateway ||
		envMap["ANTHROPIC_AUTH_TOKEN"] != target.Key || envMap["ANTHROPIC_MODEL"] != target.Model {
		t.Fatalf("env = %+v", envMap)
	}
	if _, ok := envMap["ANTHROPIC_API_KEY"]; ok {
		t.Fatal("conflicting API key was preserved")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows ignores Unix permission bits, so only assert the private mode
	// where it is meaningful.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("settings mode = %04o", info.Mode().Perm())
	}
	backup, err := os.ReadFile(result.BackupPath)
	if err != nil || string(backup) != original {
		t.Fatalf("backup = %q, %v", backup, err)
	}
	resultJSON, _ := json.Marshal(result)
	if strings.Contains(string(resultJSON), target.Key) {
		t.Fatal("result exposed the client key")
	}
}

func TestApplyIsIdempotentAndKeepsOneBackup(t *testing.T) {
	env := testEnvironment(t)
	writeTestSettings(t, env, `{"theme":"dark","env":{"KEEP":"1"}}`)
	target := Target{GatewayBaseURL: testGateway, Model: "model-a", Key: "cline_key", KeyRef: "ref-a"}
	plan, err := PlanClaudeCode(env, target)
	if err != nil {
		t.Fatal(err)
	}
	first, err := ApplyClaudeCode(env, target, plan.PlanHash)
	if err != nil {
		t.Fatal(err)
	}
	secondPlan, err := PlanClaudeCode(env, target)
	if err != nil {
		t.Fatal(err)
	}
	if !secondPlan.AlreadyConfigured || len(secondPlan.Changes) != 0 || secondPlan.WillBackup {
		t.Fatalf("second plan = %+v", secondPlan)
	}
	second, err := ApplyClaudeCode(env, target, secondPlan.PlanHash)
	if err != nil || !second.Verified || !second.AlreadyConfigured || second.Applied {
		t.Fatalf("second apply = %+v, %v", second, err)
	}
	backups, err := filepath.Glob(testSettingsPath(t, env) + ".routenest-backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v, %v", backups, err)
	}
	root := readJSONMap(t, testSettingsPath(t, env))
	if root["theme"] != "dark" {
		t.Fatalf("unrelated setting lost: %+v", root)
	}
	if first.BackupPath == "" {
		t.Fatal("existing settings were not backed up")
	}
}

func TestInvalidConfigurationIsNeverReplaced(t *testing.T) {
	for _, body := range []string{`{`, `[]`, `null`, `{"env":[]}`, `{"model":42}`, `{"env":{"ANTHROPIC_BASE_URL":42}}`} {
		t.Run(body, func(t *testing.T) {
			env := testEnvironment(t)
			path := writeTestSettings(t, env, body)
			_, err := PlanClaudeCode(env, Target{GatewayBaseURL: testGateway, Model: "m", Key: "k"})
			if !errors.Is(err, ErrInvalidConfiguration) {
				t.Fatalf("error = %v", err)
			}
			data, _ := os.ReadFile(path)
			if string(data) != body {
				t.Fatalf("invalid file changed: %q", data)
			}
		})
	}
}

func TestPlanDoesNotDisplayCredentialsFromAnExistingBaseURL(t *testing.T) {
	env := testEnvironment(t)
	writeTestSettings(t, env, `{"env":{"ANTHROPIC_BASE_URL":"https://user:secret@api.example.test/path?token=secret"}}`)
	plan, err := PlanClaudeCode(env, Target{GatewayBaseURL: testGateway, Model: "m", Key: "k", KeyRef: "ref"})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(plan)
	if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "user:") {
		t.Fatalf("plan displayed base URL credentials: %s", encoded)
	}
}

func TestApplyRejectsChangedPreview(t *testing.T) {
	env := testEnvironment(t)
	path := writeTestSettings(t, env, `{"theme":"dark"}`)
	target := Target{GatewayBaseURL: testGateway, Model: "m", Key: "k", KeyRef: "ref"}
	plan, err := PlanClaudeCode(env, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"theme":"light"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyClaudeCode(env, target, plan.PlanHash); !errors.Is(err, ErrPlanChanged) {
		t.Fatalf("error = %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != `{"theme":"light"}` {
		t.Fatalf("changed file was overwritten: %s", data)
	}
}

func TestApplyRejectsReadOnlyAndSymlinkedFiles(t *testing.T) {
	env := testEnvironment(t)
	target := Target{GatewayBaseURL: testGateway, Model: "m", Key: "k"}
	path := writeTestSettings(t, env, `{}`)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanClaudeCode(env, target); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only error = %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(env.Home, "real.json")
	if err := os.WriteFile(real, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := PlanClaudeCode(env, target); !errors.Is(err, ErrSymlink) {
		t.Fatalf("symlink error = %v", err)
	}
}

func TestApplyReportsPermissionFailureWithoutChangingOriginal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	if runtime.GOOS == "windows" {
		t.Skip("chmod 0500 does not deny writes on Windows")
	}
	env := testEnvironment(t)
	path := writeTestSettings(t, env, `{"theme":"dark"}`)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	target := Target{GatewayBaseURL: testGateway, Model: "m", Key: "k", KeyRef: "ref"}
	plan, err := PlanClaudeCode(env, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyClaudeCode(env, target, plan.PlanHash); !errors.Is(err, ErrWriteFailed) {
		t.Fatalf("error = %v", err)
	}
	_ = os.Chmod(dir, 0o700)
	data, _ := os.ReadFile(path)
	if string(data) != `{"theme":"dark"}` {
		t.Fatalf("original changed: %s", data)
	}
}

func TestVerificationFailureRestoresOriginal(t *testing.T) {
	env := testEnvironment(t)
	original := `{"theme":"dark","env":{"KEEP":"1"}}`
	path := writeTestSettings(t, env, original)
	target := Target{GatewayBaseURL: testGateway, Model: "m", Key: "k", KeyRef: "ref"}
	plan, err := PlanClaudeCode(env, target)
	if err != nil {
		t.Fatal(err)
	}
	_, err = applyClaudeCode(env, target, plan.PlanHash, applyOptions{
		afterWrite: func(path string) error {
			return os.WriteFile(path, []byte(`{"corrupt":`), 0o600)
		},
	})
	if !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("error = %v", err)
	}
	data, readErr := os.ReadFile(path)
	if readErr != nil || string(data) != original {
		t.Fatalf("restored settings = %q, %v", data, readErr)
	}
	backups, _ := filepath.Glob(path + ".routenest-backup-*")
	if len(backups) != 1 {
		t.Fatalf("backup = %v", backups)
	}
}

func TestApplyCreatesPrivateFileWithoutBackup(t *testing.T) {
	env := testEnvironment(t)
	target := Target{GatewayBaseURL: testGateway, Model: "m", Key: "k", KeyRef: "ref"}
	plan, err := PlanClaudeCode(env, target)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.WillCreate || plan.WillBackup {
		t.Fatalf("create plan = %+v", plan)
	}
	result, err := ApplyClaudeCode(env, target, plan.PlanHash)
	if err != nil || !result.Applied || !result.Verified || result.BackupPath != "" {
		t.Fatalf("apply = %+v, %v", result, err)
	}
	path := testSettingsPath(t, env)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows ignores Unix permission bits, so only assert the private mode
	// where it is meaningful.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode = %04o", info.Mode().Perm())
	}
	backups, _ := filepath.Glob(path + ".routenest-backup-*")
	if len(backups) != 0 {
		t.Fatalf("new file created a backup: %v", backups)
	}
}

func TestDifferentKeyAndIdentityCannotReusePreview(t *testing.T) {
	env := testEnvironment(t)
	writeTestSettings(t, env, `{}`)
	first := Target{GatewayBaseURL: testGateway, Model: "m", Key: "key-one", KeyRef: "one"}
	plan, err := PlanClaudeCode(env, first)
	if err != nil {
		t.Fatal(err)
	}
	second := Target{GatewayBaseURL: testGateway, Model: "m", Key: "key-two", KeyRef: "two"}
	if _, err := ApplyClaudeCode(env, second, plan.PlanHash); !errors.Is(err, ErrPlanChanged) {
		t.Fatalf("error = %v", err)
	}
}

func TestUnsupportedClientsAreExplicit(t *testing.T) {
	clients := UnsupportedClients()
	if len(clients) != 2 {
		t.Fatalf("unsupported clients = %+v", clients)
	}
	for _, client := range clients {
		if client.Supported || client.AutomaticSetup || client.Status != "unsupported" || client.Detail == "" {
			t.Fatalf("unsupported client = %+v", client)
		}
	}
}

func TestRelativeConfigDirIsRejected(t *testing.T) {
	env := testEnvironment(t)
	env.ConfigDir = ".claude-custom"
	status := DetectClaudeCode(env, testGateway, nil)
	if status.Status != "unsupported" || status.AutomaticSetup || status.Detail != "unsupported_config_location" {
		t.Fatalf("status = %+v", status)
	}
	if _, err := PlanClaudeCode(env, Target{GatewayBaseURL: testGateway, Model: "m", Key: "k"}); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("plan error = %v", err)
	}
}

func TestWindowsDoesNotAdvertisePosixPermissionChanges(t *testing.T) {
	env := Environment{GOOS: "windows", Home: t.TempDir()}
	bin := filepath.Join(env.Home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude.exe"), []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeTestSettings(t, env, `{"theme":"dark"}`)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanClaudeCode(env, Target{GatewayBaseURL: testGateway, Model: "m", Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if containsChange(plan.Changes, "file.permissions", "set") || containsWarning(plan.Warnings, "file_permissions_tightened") {
		t.Fatalf("windows plan advertised POSIX permissions: %+v", plan)
	}
}

func TestMissingExecutableBlocksPlanning(t *testing.T) {
	env := testEnvironment(t)
	if err := os.Remove(filepath.Join(env.Home, ".local", "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanClaudeCode(env, Target{GatewayBaseURL: testGateway, Model: "m", Key: "k"}); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("error = %v", err)
	}
}

func containsChange(changes []Change, key, action string) bool {
	for _, change := range changes {
		if change.Key == key && change.Action == action {
			return true
		}
	}
	return false
}

func containsWarning(warnings []string, code string) bool {
	for _, warning := range warnings {
		if warning == code {
			return true
		}
	}
	return false
}
