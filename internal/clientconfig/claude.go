// Package clientconfig implements the local, allowlisted configuration files
// for AI clients that RouteNest Desktop can configure automatically. It is a
// pure filesystem package: callers supply the environment and target, and no
// network, process execution, credential creation or persistence other than the
// named client file is performed.
package clientconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	ClaudeCodeID = "claude-code"

	planVersion        = "claude-code-settings-v1"
	maxModelLength     = 512
	maxKeyLength       = 4096
	maxKeyRefLength    = 128
	managedSettings    = "managed-settings.json"
	managedSettingsDir = "managed-settings.d"
)

var (
	ErrUnsupported          = errors.New("automatic client setup is not supported")
	ErrNotInstalled         = errors.New("client executable was not detected")
	ErrInvalidTarget        = errors.New("client setup target is invalid")
	ErrInvalidConfiguration = errors.New("client configuration is invalid")
	ErrReadOnly             = errors.New("client configuration is read-only")
	ErrSymlink              = errors.New("client configuration is a symbolic link")
	ErrUnsafePath           = errors.New("client configuration location is unsupported")
	ErrPlanChanged          = errors.New("client configuration changed after preview")
	ErrWriteFailed          = errors.New("client configuration could not be written")
	ErrVerificationFailed   = errors.New("client configuration could not be verified")
	ErrKeyUnavailable       = errors.New("client API key is unavailable")
	ErrKeyStoreUnavailable  = errors.New("client API key store is unavailable")
	ErrModelUnavailable     = errors.New("selected model is unavailable")
)

// Environment describes the desktop user's local client installation. It is
// explicit so tests never touch the developer's real home directory.
type Environment struct {
	GOOS         string
	Home         string
	ConfigDir    string
	Path         string
	ProgramFiles string
}

func DefaultEnvironment() Environment {
	home, _ := os.UserHomeDir()
	return Environment{
		GOOS:         runtime.GOOS,
		Home:         home,
		ConfigDir:    strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")),
		Path:         os.Getenv("PATH"),
		ProgramFiles: os.Getenv("ProgramFiles"),
	}
}

// ClientStatus is the read-only detection result shown in Quick Start.
type ClientStatus struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Supported       bool     `json:"supported"`
	AutomaticSetup  bool     `json:"automaticSetup"`
	Installed       bool     `json:"installed"`
	Status          string   `json:"status"`
	Detail          string   `json:"detail,omitempty"`
	ConfigPath      string   `json:"configPath,omitempty"`
	ConfigExists    bool     `json:"configExists"`
	ManagedSettings []string `json:"managedSettings,omitempty"`
}

// KeyMatcher reports whether a token found in the client configuration matches
// a currently configured RouteNest client key. The key itself never leaves the
// caller.
type KeyMatcher func(string) bool

// DetectClaudeCode inspects only allowlisted locations and never runs the client
// binary. A configuration directory alone does not count as installed.
func DetectClaudeCode(env Environment, gatewayBase string, keyKnown KeyMatcher) ClientStatus {
	status := ClientStatus{
		ID:             ClaudeCodeID,
		Name:           "Claude Code",
		Supported:      true,
		AutomaticSetup: true,
		Status:         "not_installed",
		Detail:         "executable_not_found",
	}
	path, err := ClaudeConfigPath(env)
	if err != nil {
		status.Status = "unsupported"
		status.AutomaticSetup = false
		status.Detail = "unsupported_config_location"
		return status
	}
	status.ConfigPath = path
	status.ManagedSettings = presentManagedSettings(env)
	if info, statErr := os.Lstat(path); statErr == nil {
		status.ConfigExists = true
		_ = info
	}

	executable := findExecutable(env, "claude")
	if executable == "" {
		return status
	}
	status.Installed = true
	status.Status = "installed"

	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		status.Detail = "not_configured"
		return status
	}
	if err != nil {
		status.Status = "unsupported"
		status.AutomaticSetup = false
		status.Detail = "unreadable_configuration"
		return status
	}
	if info.Mode()&os.ModeSymlink != 0 {
		status.Status = "unsupported"
		status.AutomaticSetup = false
		status.Detail = "symlink_configuration"
		return status
	}
	if !info.Mode().IsRegular() {
		status.Status = "invalid_configuration"
		status.AutomaticSetup = false
		status.Detail = "invalid_configuration"
		return status
	}
	data, err := os.ReadFile(path)
	if err != nil {
		status.Status = "unsupported"
		status.AutomaticSetup = false
		status.Detail = "unreadable_configuration"
		return status
	}
	root, err := decodeSettings(data)
	if err != nil {
		status.Status = "invalid_configuration"
		status.AutomaticSetup = false
		status.Detail = "invalid_json"
		return status
	}
	envValues, _, err := settingsEnv(root)
	if err != nil {
		status.Status = "invalid_configuration"
		status.AutomaticSetup = false
		status.Detail = "invalid_environment_block"
		return status
	}
	if modelValue, ok := root["model"]; ok && modelValue != nil {
		if _, ok := modelValue.(string); !ok {
			status.Status = "invalid_configuration"
			status.AutomaticSetup = false
			status.Detail = "invalid_configuration"
			return status
		}
	}
	if err := validateRelevantEnv(envValues); err != nil {
		status.Status = "invalid_configuration"
		status.AutomaticSetup = false
		status.Detail = "invalid_configuration"
		return status
	}
	base := stringValue(envValues["ANTHROPIC_BASE_URL"])
	token := stringValue(envValues["ANTHROPIC_AUTH_TOKEN"])
	if token == "" {
		token = stringValue(envValues["ANTHROPIC_API_KEY"])
	}
	if base == "" {
		status.Detail = "not_configured"
		return status
	}
	if sameURL(base, gatewayBase) {
		if token != "" && keyKnown != nil && keyKnown(token) {
			status.Status = "connected"
			status.Detail = "connected"
			return status
		}
		if token == "" {
			status.Detail = "missing_key"
		} else {
			status.Detail = "key_not_recognized"
		}
		return status
	}
	if sameEndpoint(base, strings.TrimSuffix(gatewayBase, "/")+"/v1") {
		status.Detail = "endpoint_v1"
		return status
	}
	status.Status = "other_provider"
	status.Detail = "other_provider"
	return status
}

// UnsupportedClients documents the clients RoutNest Desktop does not configure
// automatically. They remain available through the existing manual examples.
func UnsupportedClients() []ClientStatus {
	return []ClientStatus{
		{
			ID: "codex-cli", Name: "Codex CLI", Supported: false, AutomaticSetup: false,
			Status: "unsupported", Detail: "responses_subset_unverified",
		},
		{
			ID: "cline-roo", Name: "Cline / Roo Code", Supported: false, AutomaticSetup: false,
			Status: "unsupported", Detail: "no_programmatic_configuration",
		},
	}
}

type Change struct {
	Key           string `json:"key"`
	Action        string `json:"action"`
	Before        string `json:"before,omitempty"`
	After         string `json:"after,omitempty"`
	BeforePresent bool   `json:"beforePresent,omitempty"`
	AfterPresent  bool   `json:"afterPresent,omitempty"`
	Sensitive     bool   `json:"sensitive,omitempty"`
}

type Plan struct {
	Client            string   `json:"client"`
	ConfigPath        string   `json:"configPath"`
	FileExists        bool     `json:"fileExists"`
	WillCreate        bool     `json:"willCreate"`
	WillModify        bool     `json:"willModify"`
	AlreadyConfigured bool     `json:"alreadyConfigured"`
	WillBackup        bool     `json:"willBackup"`
	Changes           []Change `json:"changes"`
	Warnings          []string `json:"warnings"`
	Prerequisites     []string `json:"prerequisites"`
	ManagedSettings   []string `json:"managedSettings,omitempty"`
	PlanHash          string   `json:"planHash"`

	original     []byte
	originalMode fs.FileMode
	next         []byte
	nextMode     fs.FileMode
	desired      map[string]any
}

type Target struct {
	GatewayBaseURL string
	Model          string
	Key            string
	KeyRef         string
}

type Result struct {
	Client            string   `json:"client"`
	ConfigPath        string   `json:"configPath"`
	Applied           bool     `json:"applied"`
	AlreadyConfigured bool     `json:"alreadyConfigured"`
	Verified          bool     `json:"verified"`
	BackupPath        string   `json:"backupPath,omitempty"`
	Changes           []Change `json:"changes"`
	Warnings          []string `json:"warnings"`
	Prerequisites     []string `json:"prerequisites"`
}

// PlanClaudeCode builds a complete change plan without modifying anything. It
// rejects malformed, read-only and symlinked settings rather than replacing them.
func PlanClaudeCode(env Environment, target Target) (Plan, error) {
	return planClaudeCode(env, target)
}

func planClaudeCode(env Environment, target Target) (Plan, error) {
	if err := validateTarget(target); err != nil {
		return Plan{}, err
	}
	if findExecutable(env, "claude") == "" {
		return Plan{}, ErrNotInstalled
	}
	path, err := ClaudeConfigPath(env)
	if err != nil {
		return Plan{}, err
	}
	managed := presentManagedSettings(env)
	plan := Plan{
		Client:          ClaudeCodeID,
		ConfigPath:      path,
		ManagedSettings: managed,
		Prerequisites:   []string{"restart_client"},
	}

	original, originalMode, exists, err := readSettingsFile(path)
	if err != nil {
		return Plan{}, err
	}
	plan.FileExists = exists
	plan.original = original
	plan.originalMode = originalMode
	plan.nextMode = 0o600
	if exists {
		plan.nextMode = originalMode.Perm()
		if env.GOOS != "windows" && plan.nextMode&0o077 != 0 {
			plan.nextMode = 0o600
		}
	}

	root := map[string]any{}
	if exists {
		root, err = decodeSettings(original)
		if err != nil {
			return Plan{}, ErrInvalidConfiguration
		}
	}
	envValues, envPresent, err := settingsEnv(root)
	if err != nil {
		return Plan{}, err
	}
	if modelValue, ok := root["model"]; ok && modelValue != nil {
		if _, ok := modelValue.(string); !ok {
			return Plan{}, ErrInvalidConfiguration
		}
	}
	if err := validateRelevantEnv(envValues); err != nil {
		return Plan{}, err
	}

	next, err := cloneMap(root)
	if err != nil {
		return Plan{}, ErrInvalidConfiguration
	}
	nextEnv, _, err := settingsEnv(next)
	if err != nil {
		return Plan{}, err
	}
	if next == nil {
		next = map[string]any{}
	}
	if !envPresent || next["env"] == nil {
		nextEnv = map[string]any{}
	}
	next["env"] = nextEnv

	base := normalizeBaseURL(target.GatewayBaseURL)
	previousBase := stringValue(envValues["ANTHROPIC_BASE_URL"])
	previousToken := stringValue(envValues["ANTHROPIC_AUTH_TOKEN"])
	previousAPIKey, apiKeyPresent := envValues["ANTHROPIC_API_KEY"]
	previousModel := stringValue(envValues["ANTHROPIC_MODEL"])
	currentModel, _ := root["model"].(string)

	if previousBase != base {
		plan.Changes = append(plan.Changes, baseChange(previousBase, base))
		nextEnv["ANTHROPIC_BASE_URL"] = base
	}
	if previousToken != target.Key {
		plan.Changes = append(plan.Changes, Change{
			Key: "env.ANTHROPIC_AUTH_TOKEN", Action: "set", Sensitive: true,
			BeforePresent: previousToken != "", AfterPresent: true,
		})
		nextEnv["ANTHROPIC_AUTH_TOKEN"] = target.Key
	}
	if apiKeyPresent && previousAPIKey != nil {
		plan.Changes = append(plan.Changes, Change{
			Key: "env.ANTHROPIC_API_KEY", Action: "remove", Sensitive: true, BeforePresent: true,
		})
		delete(nextEnv, "ANTHROPIC_API_KEY")
	}
	if previousModel != target.Model {
		plan.Changes = append(plan.Changes, Change{
			Key: "env.ANTHROPIC_MODEL", Action: "set", Before: previousModel, After: target.Model,
			BeforePresent: previousModel != "", AfterPresent: true,
		})
		nextEnv["ANTHROPIC_MODEL"] = target.Model
	}
	if currentModel != target.Model {
		plan.Changes = append(plan.Changes, Change{
			Key: "model", Action: "set", Before: currentModel, After: target.Model,
			BeforePresent: currentModel != "", AfterPresent: true,
		})
		next["model"] = target.Model
	}

	plan.Warnings = append(plan.Warnings,
		"plaintext_credential", "managed_settings_may_override",
		"shell_environment_may_override", "project_settings_may_override",
	)
	if helper, ok := root["apiKeyHelper"]; ok && helper != nil {
		plan.Warnings = append(plan.Warnings, "api_key_helper_conflict")
	}
	if truthyEnv(envValues["CLAUDE_CODE_USE_BEDROCK"]) || truthyEnv(envValues["CLAUDE_CODE_USE_VERTEX"]) {
		plan.Warnings = append(plan.Warnings, "bedrock_or_vertex_environment")
	}
	if apiKeyPresent && previousAPIKey != nil {
		plan.Warnings = append(plan.Warnings, "existing_api_key_removed")
	}
	if previousBase != "" && !sameURL(previousBase, base) {
		plan.Warnings = append(plan.Warnings, "endpoint_was_other_provider")
	}
	if previousModel != "" && previousModel != target.Model {
		plan.Warnings = append(plan.Warnings, "model_environment_updated")
	}
	if env.GOOS != "windows" && exists && plan.nextMode != originalMode.Perm() {
		plan.Warnings = append(plan.Warnings, "file_permissions_tightened")
		plan.Changes = append(plan.Changes, Change{
			Key: "file.permissions", Action: "set",
			Before: fmt.Sprintf("%04o", originalMode.Perm()), After: fmt.Sprintf("%04o", plan.nextMode),
		})
	}
	if len(plan.Changes) > 0 && exists {
		plan.Warnings = append(plan.Warnings, "existing_file_backed_up")
	}
	if len(plan.ManagedSettings) > 0 {
		plan.Prerequisites = append(plan.Prerequisites, "review_managed_settings")
	}
	if helper, ok := root["apiKeyHelper"]; ok && helper != nil {
		plan.Prerequisites = append(plan.Prerequisites, "review_api_key_helper")
	}
	plan.Warnings = dedupe(plan.Warnings)
	plan.Prerequisites = dedupe(plan.Prerequisites)

	if len(plan.Changes) == 0 {
		plan.AlreadyConfigured = true
		plan.PlanHash = digest(env, target, path, exists, original, originalMode)
		return plan, nil
	}
	plan.WillCreate = !exists
	plan.WillModify = exists
	plan.WillBackup = exists

	encoded, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return Plan{}, ErrInvalidConfiguration
	}
	encoded = append(encoded, '\n')
	plan.next = encoded
	plan.desired = next
	plan.PlanHash = digest(env, target, path, exists, original, originalMode)
	return plan, nil
}

// ApplyClaudeCode re-plans, compares the preview hash, backs up an existing file,
// writes atomically, then re-reads and verifies the complete settings object.
func ApplyClaudeCode(env Environment, target Target, planHash string) (Result, error) {
	return applyClaudeCode(env, target, planHash, applyOptions{})
}

type applyOptions struct {
	now        func() time.Time
	afterWrite func(string) error
}

func applyClaudeCode(env Environment, target Target, planHash string, options applyOptions) (Result, error) {
	plan, err := planClaudeCode(env, target)
	if err != nil {
		return Result{}, err
	}
	result := Result{
		Client: plan.Client, ConfigPath: plan.ConfigPath, AlreadyConfigured: plan.AlreadyConfigured,
		Changes: plan.Changes, Warnings: plan.Warnings, Prerequisites: plan.Prerequisites,
	}
	if planHash == "" || plan.PlanHash != planHash {
		return Result{}, ErrPlanChanged
	}
	if plan.AlreadyConfigured {
		result.Verified = true
		return result, nil
	}
	if !plan.WillCreate && !plan.WillModify {
		return Result{}, ErrWriteFailed
	}

	if plan.WillBackup {
		now := time.Now
		if options.now != nil {
			now = options.now
		}
		backup, err := createBackup(plan.ConfigPath, plan.original, now())
		if err != nil {
			return Result{}, fmt.Errorf("%w: backup: %v", ErrWriteFailed, err)
		}
		result.BackupPath = backup
	}
	if err := writeAtomic(plan.ConfigPath, plan.next, plan.nextMode); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrWriteFailed, err)
	}
	if options.afterWrite != nil {
		if err := options.afterWrite(plan.ConfigPath); err != nil {
			_ = restore(plan)
			return Result{}, fmt.Errorf("%w: %v", ErrVerificationFailed, err)
		}
	}
	if err := verifyApplied(plan, env.GOOS); err != nil {
		if restoreErr := restore(plan); restoreErr != nil {
			return Result{}, fmt.Errorf("%w (restore failed: %v)", ErrVerificationFailed, restoreErr)
		}
		return Result{}, err
	}
	result.Applied = true
	result.Verified = true
	return result, nil
}

// ClaudeConfigPath returns only the official user settings path.
func ClaudeConfigPath(env Environment) (string, error) {
	if env.Home == "" {
		return "", ErrUnsafePath
	}
	dir := env.ConfigDir
	if dir != "" {
		if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
			return "", ErrUnsafePath
		}
		return filepath.Join(filepath.Clean(dir), "settings.json"), nil
	}
	if !filepath.IsAbs(env.Home) || strings.ContainsRune(env.Home, 0) {
		return "", ErrUnsafePath
	}
	return filepath.Join(filepath.Clean(env.Home), ".claude", "settings.json"), nil
}

func validateTarget(target Target) error {
	base, err := parseBaseURL(target.GatewayBaseURL)
	if err != nil || base == "" {
		return ErrInvalidTarget
	}
	if target.Model == "" || len(target.Model) > maxModelLength || !utf8.ValidString(target.Model) || hasControl(target.Model) {
		return ErrInvalidTarget
	}
	if target.Key == "" || len(target.Key) > maxKeyLength || strings.TrimSpace(target.Key) != target.Key || hasControl(target.Key) {
		return ErrInvalidTarget
	}
	if target.KeyRef != "" && (len(target.KeyRef) > maxKeyRefLength || hasControl(target.KeyRef)) {
		return ErrInvalidTarget
	}
	return nil
}

func parseBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ErrInvalidTarget
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", ErrInvalidTarget
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", ErrInvalidTarget
	}
	if parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrInvalidTarget
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", ErrInvalidTarget
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

func normalizeBaseURL(raw string) string {
	base, err := parseBaseURL(raw)
	if err != nil {
		return strings.TrimSuffix(strings.TrimSpace(raw), "/")
	}
	return base
}

func sameURL(a, b string) bool {
	left, err := parseBaseURL(a)
	if err != nil {
		return false
	}
	right, err := parseBaseURL(b)
	if err != nil {
		return false
	}
	return strings.EqualFold(left, right)
}

func sameEndpoint(a, b string) bool {
	left, err := url.Parse(strings.TrimSpace(a))
	if err != nil || left.Host == "" || left.User != nil || left.RawQuery != "" || left.Fragment != "" {
		return false
	}
	right, err := url.Parse(strings.TrimSpace(b))
	if err != nil || right.Host == "" || right.User != nil || right.RawQuery != "" || right.Fragment != "" {
		return false
	}
	leftPath := strings.TrimSuffix(left.EscapedPath(), "/")
	rightPath := strings.TrimSuffix(right.EscapedPath(), "/")
	return strings.EqualFold(left.Scheme, right.Scheme) && strings.EqualFold(left.Host, right.Host) && leftPath == rightPath
}

func settingsEnv(root map[string]any) (map[string]any, bool, error) {
	raw, ok := root["env"]
	if !ok || raw == nil {
		return map[string]any{}, false, nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return nil, false, ErrInvalidConfiguration
	}
	return values, true, nil
}

func validateRelevantEnv(values map[string]any) error {
	for _, key := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_MODEL"} {
		raw, ok := values[key]
		if !ok || raw == nil {
			continue
		}
		if _, ok := raw.(string); !ok {
			return ErrInvalidConfiguration
		}
	}
	return nil
}

func decodeSettings(data []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, ErrInvalidConfiguration
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil || root == nil {
		return nil, ErrInvalidConfiguration
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrInvalidConfiguration
	}
	return root, nil
}

func cloneMap(root map[string]any) (map[string]any, error) {
	data, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	return decodeSettings(data)
}

func readSettingsFile(path string) ([]byte, fs.FileMode, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0o600, false, nil
	}
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, 0, false, ErrReadOnly
		}
		return nil, 0, false, ErrInvalidConfiguration
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, 0, false, ErrSymlink
	}
	if !info.Mode().IsRegular() {
		return nil, 0, false, ErrInvalidConfiguration
	}
	if info.Mode().Perm()&0o200 == 0 {
		return nil, 0, false, ErrReadOnly
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, 0, false, ErrReadOnly
		}
		return nil, 0, false, ErrInvalidConfiguration
	}
	return data, info.Mode(), true, nil
}

func writeAtomic(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if info, err := os.Stat(dir); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	} else if !info.IsDir() {
		return errors.New("configuration parent is not a directory")
	}
	temp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".routenest-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
		}
	}()
	if err := temp.Chmod(mode.Perm()); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	cleanup = false
	if parent, err := os.Open(dir); err == nil {
		_ = parent.Sync()
		_ = parent.Close()
	}
	return nil
}

func createBackup(path string, original []byte, now time.Time) (string, error) {
	dir := filepath.Dir(path)
	stamp := now.UTC().Format("20060102T150405Z")
	base := filepath.Base(path)
	for attempt := 0; attempt < 100; attempt++ {
		suffix := ""
		if attempt > 0 {
			suffix = fmt.Sprintf("-%d", attempt)
		}
		backup := filepath.Join(dir, base+".routenest-backup-"+stamp+suffix)
		file, err := os.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := file.Write(original); err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			_ = os.Remove(backup)
			if err != nil {
				return "", err
			}
			return "", closeErr
		}
		return backup, nil
	}
	return "", errors.New("backup name collision limit exceeded")
}

func verifyApplied(plan Plan, goos string) error {
	info, err := os.Lstat(plan.ConfigPath)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrVerificationFailed, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ErrVerificationFailed
	}
	data, err := os.ReadFile(plan.ConfigPath)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrVerificationFailed, err)
	}
	got, err := decodeSettings(data)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrVerificationFailed, err)
	}
	if !reflect.DeepEqual(got, plan.desired) {
		return ErrVerificationFailed
	}
	if goos != "windows" && info.Mode().Perm() != plan.nextMode.Perm() {
		return fmt.Errorf("%w: permissions", ErrVerificationFailed)
	}
	return nil
}

func restore(plan Plan) error {
	if plan.FileExists {
		return writeAtomic(plan.ConfigPath, plan.original, plan.originalMode)
	}
	if err := os.Remove(plan.ConfigPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func digest(env Environment, target Target, path string, exists bool, original []byte, mode fs.FileMode) string {
	keySum := sha256.Sum256([]byte(target.Key))
	keyIdentity := hex.EncodeToString(keySum[:])
	if target.KeyRef != "" {
		keyIdentity += ":" + target.KeyRef
	}
	hash := sha256.New()
	for _, value := range []string{
		planVersion, env.GOOS, filepath.Clean(path), normalizeBaseURL(target.GatewayBaseURL),
		target.Model, keyIdentity, fmt.Sprintf("%t", exists), fmt.Sprintf("%04o", mode.Perm()),
	} {
		_, _ = hash.Write([]byte(value))
		_, _ = hash.Write([]byte{0})
	}
	if exists {
		_, _ = hash.Write(original)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func baseChange(before, after string) Change {
	return Change{
		Key: "env.ANTHROPIC_BASE_URL", Action: "set",
		Before: displayURL(before), After: after, BeforePresent: before != "", AfterPresent: after != "",
	}
}

func displayURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func truthyEnv(value any) bool {
	text := strings.ToLower(strings.TrimSpace(stringValue(value)))
	return text == "1" || text == "true" || text == "yes" || text == "on"
}

func hasControl(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func dedupe(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := values[:0]
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func findExecutable(env Environment, base string) string {
	var dirs []string
	if env.Path != "" {
		dirs = append(dirs, filepath.SplitList(env.Path)...)
	}
	dirs = append(dirs, knownExecutableDirs(env)...)
	names := executableNames(env.GOOS, base)
	seen := map[string]bool{}
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			if isExecutableFile(candidate, env.GOOS) {
				return candidate
			}
		}
	}
	return ""
}

func knownExecutableDirs(env Environment) []string {
	if env.Home == "" {
		return nil
	}
	dirs := []string{
		filepath.Join(env.Home, ".local", "bin"),
		filepath.Join(env.Home, ".claude", "local"),
		filepath.Join(env.Home, "bin"),
	}
	if env.GOOS == "windows" {
		dirs = append(dirs,
			filepath.Join(env.Home, "AppData", "Roaming", "npm"),
			filepath.Join(env.Home, "AppData", "Local", "Programs", "claude"),
			filepath.Join(env.Home, "AppData", "Local", "Claude"),
		)
	} else {
		dirs = append(dirs, "/usr/local/bin", "/opt/homebrew/bin", "/usr/bin")
	}
	return dirs
}

func executableNames(goos, base string) []string {
	if goos == "windows" {
		return []string{base + ".exe", base + ".cmd", base + ".bat", base}
	}
	return []string{base}
}

func isExecutableFile(path, goos string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if goos == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}

func managedSettingsPaths(env Environment) []string {
	switch env.GOOS {
	case "darwin":
		root := "/Library/Application Support/ClaudeCode"
		return []string{filepath.Join(root, managedSettings), filepath.Join(root, managedSettingsDir)}
	case "windows":
		root := env.ProgramFiles
		if root == "" {
			root = `C:\Program Files`
		}
		root = filepath.Join(root, "ClaudeCode")
		return []string{filepath.Join(root, managedSettings), filepath.Join(root, managedSettingsDir)}
	default:
		root := "/etc/claude-code"
		return []string{filepath.Join(root, managedSettings), filepath.Join(root, managedSettingsDir)}
	}
}

func presentManagedSettings(env Environment) []string {
	var found []string
	for _, path := range managedSettingsPaths(env) {
		if _, err := os.Stat(path); err == nil {
			found = append(found, path)
		}
	}
	sort.Strings(found)
	return found
}
