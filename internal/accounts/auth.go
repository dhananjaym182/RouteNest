package accounts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"routenest/internal/domain"
	"routenest/internal/platform"
	clineupstream "routenest/internal/upstream/cline"
)

// Domain aliases keep the moved pool/auth code terse; they are the same types
// internal/domain defines, so values cross packages unchanged.
type Account = domain.Account
type AccountPool = domain.AccountPool
type Model = domain.Model
type ModelStat = domain.ModelStat

// HTTPClient is the shared outbound client, installed by internal/app so the
// WorkOS/Cline auth calls use the same egress proxy pool as other upstreams.
var HTTPClient *http.Client

func httpClientOrDefault() *http.Client {
	if HTTPClient != nil {
		return HTTPClient
	}
	return http.DefaultClient
}

var clineAuthConfig = clineupstream.DefaultConfig()

type credentials struct {
	RefreshToken string `json:"refreshToken"`
}

// Type aliases keep existing call sites on the package implementations.
type deviceAuthResp = clineupstream.DeviceAuth
type authenticateResp = clineupstream.Authenticate
type clineAuthResp = clineupstream.AuthResponse
type clineRefreshResp = clineupstream.RefreshResponse

var (
	credentialsPath string
	credsPathMu     sync.Mutex
)

// ensureCredentialsPath resolves the credentials file path on first use.
func ensureCredentialsPath() {
	credsPathMu.Lock()
	defer credsPathMu.Unlock()
	if credentialsPath == "" {
		credentialsPath = findCredentialsFile()
	}
}

func findCredentialsFile() string {
	// 数据目录环境变量（ROUTENEST_DATA_DIR，旧 CLINE2API_DATA_DIR 仍兜底）
	// 与 resolveDataPath 的 exe/工作目录/主目录启发式保持一致（含旧文件迁移）。
	return platform.ResolveDataPath(".routenest-credentials.json", nil)
}

func loadCredentials() *credentials {
	ensureCredentialsPath()
	data, err := os.ReadFile(credentialsPath)
	if err != nil {
		return nil
	}
	var c credentials
	if err := json.Unmarshal(data, &c); err != nil {
		return nil
	}
	return &c
}

func saveCredentials(rt string) {
	ensureCredentialsPath()
	c := credentials{RefreshToken: rt}
	data, _ := json.MarshalIndent(c, "", "  ")
	if err := platform.WriteFileAtomic(credentialsPath, data, 0600); err != nil {
		log.Printf("Failed to save credentials: %v", err)
		return
	}
	log.Printf("Credentials saved to %s", credentialsPath)
}

func workosDeviceAuth() (*deviceAuthResp, error) {
	return clineupstream.DeviceAuthorization(context.Background(), httpClientOrDefault(), clineAuthConfig)
}

func pollWorkosToken(deviceCode string, interval, expiresIn int) (*authenticateResp, error) {
	return clineupstream.PollDeviceToken(context.Background(), httpClientOrDefault(), clineAuthConfig, deviceCode, interval, expiresIn)
}

func registerWithCline(workosAccess, workosRefresh string) (*clineAuthResp, error) {
	return clineupstream.Register(context.Background(), httpClientOrDefault(), clineAuthConfig, workosAccess, workosRefresh)
}

func isRefreshRejected(err error) bool { return clineupstream.IsRefreshRejected(err) }

func refreshClineToken(refreshToken string) (*clineRefreshResp, error) {
	return clineupstream.Refresh(context.Background(), httpClientOrDefault(), clineAuthConfig, refreshToken)
}

func refreshViaWorkOS(refreshToken string) *authenticateResp {
	return clineupstream.RefreshViaWorkOS(context.Background(), httpClientOrDefault(), clineAuthConfig, refreshToken)
}

func parseExpiry(exp any) int64 { return clineupstream.ParseExpiry(exp) }

// FindCredentialsFile resolves the on-disk credentials path (same heuristics as
// the data-dir resolver, including legacy file migration).
func FindCredentialsFile() string { return findCredentialsFile() }

// ParseExpiry normalizes an upstream expiry value to Unix milliseconds.
func ParseExpiry(exp any) int64 { return parseExpiry(exp) }

// WorkosDeviceAuth starts the WorkOS device authorization flow.
func WorkosDeviceAuth() (*deviceAuthResp, error) { return workosDeviceAuth() }

// PollWorkosToken polls the WorkOS device token endpoint.
func PollWorkosToken(deviceCode string, interval, expiresIn int) (*authenticateResp, error) {
	return pollWorkosToken(deviceCode, interval, expiresIn)
}

// RegisterWithCline exchanges WorkOS tokens for Cline credentials.
func RegisterWithCline(workosAccess, workosRefresh string) (*clineAuthResp, error) {
	return registerWithCline(workosAccess, workosRefresh)
}

// RefreshClineToken refreshes a Cline access token.
func RefreshClineToken(refreshToken string) (*clineRefreshResp, error) {
	return refreshClineToken(refreshToken)
}

// ClineAPIBase is the Cline inference base URL used by the root dispatcher.
const ClineAPIBase = clineupstream.DefaultAPIBase

// OpenBrowser opens a URL in the user's browser (exported for root admin ops).
func OpenBrowser(url string) error { return openBrowser(url) }

type browserOpener struct {
	name string
	args []string
}

func browserOpeners(goos string) []browserOpener {
	switch goos {
	case "windows":
		return []browserOpener{{name: "rundll32", args: []string{"url.dll,FileProtocolHandler"}}}
	case "darwin":
		return []browserOpener{{name: "open"}}
	default:
		return []browserOpener{
			{name: "xdg-open"},
			{name: "gio", args: []string{"open"}},
			{name: "gnome-open"},
			{name: "sensible-browser"},
			{name: "x-www-browser"},
		}
	}
}

// openBrowser reports success only after a browser opener has started without
// an immediate failure. Detached systems such as a headless service often have
// xdg-open installed but no browser or display; its non-zero exit must surface
// as an error instead of a false success toast in the console.
func openBrowser(rawURL string) error {
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return fmt.Errorf("unsupported browser URL")
	}
	return openBrowserWith(rawURL, browserOpeners(runtime.GOOS), exec.LookPath, 4*time.Second)
}

func openBrowserWith(rawURL string, openers []browserOpener, lookPath func(string) (string, error), wait time.Duration) error {
	var lastErr error
	for _, opener := range openers {
		path, err := lookPath(opener.name)
		if err != nil {
			if lastErr == nil {
				lastErr = err
			}
			continue
		}
		args := append(append([]string(nil), opener.args...), rawURL)
		cmd := exec.Command(path, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			lastErr = err
			continue
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		timer := time.NewTimer(wait)
		select {
		case err := <-done:
			timer.Stop()
			if err == nil {
				return nil
			}
			detail := strings.TrimSpace(stderr.String())
			if detail != "" {
				lastErr = fmt.Errorf("%s: %w: %s", opener.name, err, detail)
			} else {
				lastErr = fmt.Errorf("%s: %w", opener.name, err)
			}
		case <-timer.C:
			// The opener is still running and has not reported failure yet;
			// treat that as launched instead of waiting for the browser exit.
			return nil
		}
	}
	if lastErr != nil {
		return fmt.Errorf("no browser opener succeeded: %w", lastErr)
	}
	return fmt.Errorf("no browser opener found")
}
