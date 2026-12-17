package connections

// ============================================================================
// §8.3 Provider Connections：provider 作用域的登录凭据（与 Cline 账号池并存）。
// 引擎按 flowSpec 数据驱动（对齐 ExtremeRouter 的五种 flowType 中最常用的
// device_code），新增一个 provider 登录 = 往 ProviderDeviceFlows 加一条数据，
// 不新增控制流。Kilo Code 为首个具体移植（§8.3.2，步骤 4）。
// ============================================================================

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"routenest/internal/deviceflow"
	"routenest/internal/domain"
	"routenest/internal/platform"
	connectionstore "routenest/internal/store/connections"
)

// Domain aliases keep the moved connection code terse; they are the same types
// internal/domain defines, so values cross packages unchanged.
type Connection = domain.Connection
type CustomProvider = domain.CustomProvider
type ModelStat = domain.ModelStat

// HTTPClient is the shared outbound client, installed by internal/app so
// device-flow auth traffic keeps using the egress proxy pool.
var HTTPClient *http.Client

func httpClientOrDefault() *http.Client {
	if HTTPClient != nil {
		return HTTPClient
	}
	return http.DefaultClient
}

var (
	ConnectionsMu     sync.Mutex
	connections       []*Connection
	connectionsLoaded bool
	FilePath          string
	qoderRefreshMu    sync.Mutex
	refreshLocks      sync.Map // connection ID -> *sync.Mutex
)

func connectionRefreshLock(id string) *sync.Mutex {
	if id == "" {
		return &sync.Mutex{}
	}
	value, _ := refreshLocks.LoadOrStore(id, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// filePathMu guards first-use resolution of FilePath. Tests that assign FilePath
// keep their value.
var filePathMu sync.Mutex

func ensureFilePath() {
	filePathMu.Lock()
	defer filePathMu.Unlock()
	if FilePath == "" {
		FilePath = platform.ResolveDataPath(connectionstore.FileName, nil)
	}
}

func LoadConnections() {
	ensureFilePath()
	ConnectionsMu.Lock()
	defer ConnectionsMu.Unlock()
	if connectionsLoaded {
		return
	}
	connectionsLoaded = true
	list, err := connectionstore.Load(FilePath)
	if err != nil {
		platform.BackupCorruptFile(FilePath, err)
		return
	}
	connections = list
}

// saveConnectionsLocked 调用方持 ConnectionsMu。
func saveConnectionsLocked() {
	ensureFilePath()
	if err := connectionstore.Save(FilePath, connections); err != nil {
		log.Printf("connections save failed: %v", err)
	}
}

func newConnectionID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "conn_" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return "conn_" + hex.EncodeToString(b)
}

// connectionIdentityKeys survive re-login when the new result omits them.
// Secrets are deliberately excluded; the refresh token is handled separately.
var connectionIdentityKeys = []string{
	"accountId", "orgId", "orgName", "userId", "userType", "deviceId", "authMethod",
}

// UpsertConnection deduplicates by provider+email, provider+accountId, or the
// access-token fingerprint. A replacement keeps its ID, usage history, a valid
// refresh token when the new login did not return one, and stable account
// identity. A new login never overwrites a stored refresh token with "".
func UpsertConnection(c *Connection) *Connection {
	LoadConnections()
	ConnectionsMu.Lock()
	defer ConnectionsMu.Unlock()
	if c.ProviderSpecificData == nil {
		c.ProviderSpecificData = map[string]string{}
	}
	accountID := c.ProviderSpecificData["accountId"]
	fingerprint := ""
	if c.AccessToken != "" {
		sum := sha256.Sum256([]byte(c.AccessToken))
		fingerprint = hex.EncodeToString(sum[:])[:12]
	}
	for i, old := range connections {
		oldAccount := old.ProviderSpecificData["accountId"]
		same := old.Provider == c.Provider && ((c.Email != "" && old.Email == c.Email) ||
			(accountID != "" && oldAccount == accountID) ||
			(fingerprint != "" && old.ProviderSpecificData["tokenFp"] == fingerprint))
		if same {
			c.ID, c.CreatedAt = old.ID, old.CreatedAt
			c.UsageCount, c.PromptTokens, c.CompletionTokens = old.UsageCount, old.PromptTokens, old.CompletionTokens
			c.TotalTokens, c.CachedTokens, c.ModelStats = old.TotalTokens, old.CachedTokens, old.ModelStats
			if c.Email == "" {
				c.Email = old.Email
			}
			if c.RefreshToken == "" {
				c.RefreshToken = old.RefreshToken
			}
			for _, key := range connectionIdentityKeys {
				if c.ProviderSpecificData[key] == "" && old.ProviderSpecificData[key] != "" {
					c.ProviderSpecificData[key] = old.ProviderSpecificData[key]
				}
			}
			if c.Status == "" {
				c.Status = "active"
			}
			if fingerprint != "" {
				c.ProviderSpecificData["tokenFp"] = fingerprint
			}
			connections[i] = c
			saveConnectionsLocked()
			return c
		}
	}
	c.ID = newConnectionID()
	c.CreatedAt = time.Now()
	if c.Status == "" {
		c.Status = "active"
	}
	if fingerprint != "" {
		c.ProviderSpecificData["tokenFp"] = fingerprint
	}
	connections = append(connections, c)
	saveConnectionsLocked()
	return c
}

func RemoveConnection(id string) bool {
	LoadConnections()
	ConnectionsMu.Lock()
	removed := false
	for i, c := range connections {
		if c.ID == id {
			connections = append(connections[:i], connections[i+1:]...)
			saveConnectionsLocked()
			removed = true
			break
		}
	}
	ConnectionsMu.Unlock()
	if removed {
		// Wave-4: dropped connections must not linger in provider pools.
		// Prune outside ConnectionsMu — PruneConnectionRefs takes the provider
		// lock, and candidate resolution holds that lock while taking
		// ConnectionsMu (reverse order would deadlock).
		PruneConnectionRefs(id)
	}
	return removed
}

// MarkConnectionReauth 上游 401/403 且无刷新能力时调用（不锁死，用户重登即恢复）。
func MarkConnectionReauth(id string) {
	LoadConnections()
	ConnectionsMu.Lock()
	defer ConnectionsMu.Unlock()
	for _, c := range connections {
		if c.ID == id && c.Status == "active" {
			c.Status = "reauth_required"
			saveConnectionsLocked()
			return
		}
	}
}

// ---------- device-code 流程引擎 ----------

// deviceFlowSpec aliases the deviceflow package spec so existing call sites and
// tests can keep using the local name while the engine lives in its own package.
type deviceFlowSpec = deviceflow.Spec

// ProviderDeviceFlows is the mutable flow registry. Built-in specs come from
// the deviceflow package; tests may register additional entries.
var ProviderDeviceFlows = deviceflow.Specs()

// 登录会话：start 建会话并后台轮询；status 读取（对齐 Cline WorkOS 会话 UX）。
type providerLoginSession struct {
	ID         string
	Provider   string
	UserCode   string
	AuthURL    string
	CreatedAt  time.Time
	Done       bool
	Success    bool
	Error      string
	Connection *Connection
}

var (
	providerLoginMu       sync.Mutex
	providerLoginSessions = map[string]*providerLoginSession{}
)

// jsonPathString resolves a dotted JSON path; implementation lives in deviceflow.
func jsonPathString(body map[string]any, path string) string {
	return deviceflow.JSONPathString(body, path)
}

// deviceLoginResult 两种轮询模式（kilo / rfc8628）的统一成功形态。
type deviceLoginResult struct {
	token, refreshToken, email, accountID, orgID string
	orgName, userID, name, userType, deviceID    string
	enterpriseID, departmentInfo, domain         string
	expiresAtMs                                  int64 // 0 = 不过期（Kilo 语义）
	exchangedToken                               string
	exchangedExpMs                               int64
}

func newUUIDv4() (string, error) { return deviceflow.NewUUIDv4() }

func newPKCE() (verifier, challenge string, err error) { return deviceflow.NewPKCE() }

func statePollHeaders(spec deviceFlowSpec, isPoll bool) map[string]string {
	return deviceflow.StatePollHeaders(spec, isPoll)
}

// exchangeJobToken performs the optional second exchange (GitHub Copilot).
func exchangeJobToken(spec deviceFlowSpec, accessToken string) (token string, expMs int64, err error) {
	return deviceflow.ExchangeJobToken(context.Background(), OAuthHTTPClient(15*time.Second), spec, accessToken)
}

// OAuthHTTPClient routes auth traffic through the shared outbound transport
// (SOCKS5 egress proxy pool + custom dialer) like proxied chat traffic; a bare
// &http.Client{} would bypass the configured egress proxy entirely.
func OAuthHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: httpClientOrDefault().Transport}
}

func qoderExpiryMs(data map[string]any) int64 { return deviceflow.QoderExpiryMs(data) }

func epochToMs(n int64) int64 { return deviceflow.EpochToMs(n) }

// startProviderDeviceLogin initiates a flow, registers a session, and polls in
// the background. Persistence stays here; the deviceflow package only performs
// the upstream authentication exchange.
func startProviderDeviceLogin(provider string) (*providerLoginSession, error) {
	spec, ok := ProviderDeviceFlows[provider]
	if !ok {
		return nil, fmt.Errorf("no device_code flow registered for provider %q", provider)
	}
	init, err := deviceflow.Initiate(context.Background(), OAuthHTTPClient(15*time.Second), spec)
	if err != nil {
		return nil, err
	}
	sess := &providerLoginSession{
		ID:        fmt.Sprintf("plog_%d_%s", time.Now().UnixNano(), provider),
		Provider:  provider,
		UserCode:  init.UserCode,
		AuthURL:   init.VerificationURL,
		CreatedAt: time.Now(),
	}
	providerLoginMu.Lock()
	for id, old := range providerLoginSessions {
		if len(providerLoginSessions) >= 20 || time.Since(old.CreatedAt) > 15*time.Minute {
			delete(providerLoginSessions, id)
		}
	}
	providerLoginSessions[sess.ID] = sess
	providerLoginMu.Unlock()

	go func() {
		res, pollErr := pollProviderDeviceToken(spec, init.Code, init.ExpiresIn, init.Verifier)
		var conn *Connection
		if pollErr == nil {
			conn = UpsertConnection(&Connection{
				Provider: provider, AuthType: "device_code", Email: res.email,
				AccessToken: res.token, RefreshToken: res.refreshToken,
				ExpiresAt: res.expiresAtMs, Status: "active",
			})
			psd := map[string]string{}
			if res.accountID != "" {
				psd["accountId"] = res.accountID
			}
			if res.deviceID != "" {
				psd["deviceId"] = res.deviceID
			}
			if res.orgID != "" {
				psd["orgId"] = res.orgID
			}
			if res.orgName != "" {
				psd["orgName"] = res.orgName
			}
			if spec.Mode == "qoder" {
				psd["authMethod"] = "device"
				if res.userID != "" {
					psd["userId"] = res.userID
				}
				if res.name != "" {
					psd["name"] = res.name
				}
				if res.userType != "" {
					psd["userType"] = res.userType
				}
				if init.MachineID != "" {
					psd["machineId"] = init.MachineID
				}
			} else if res.exchangedToken != "" {
				psd["exchangedToken"] = res.exchangedToken
				psd["exchangedExp"] = fmt.Sprintf("%d", res.exchangedExpMs)
			}
			if res.userID != "" {
				psd["userId"] = res.userID
			}
			if res.enterpriseID != "" {
				psd["enterpriseId"] = res.enterpriseID
			}
			if res.departmentInfo != "" {
				psd["departmentInfo"] = res.departmentInfo
			}
			if res.domain != "" {
				psd["domain"] = res.domain
			}
			if len(psd) > 0 {
				ConnectionsMu.Lock()
				for k, v := range psd {
					conn.ProviderSpecificData[k] = v
				}
				saveConnectionsLocked()
				ConnectionsMu.Unlock()
			}
		}
		providerLoginMu.Lock()
		if pollErr != nil {
			sess.Done, sess.Success, sess.Error = true, false, pollErr.Error()
		} else {
			sess.Done, sess.Success, sess.Connection = true, true, conn
		}
		providerLoginMu.Unlock()
	}()
	return sess, nil
}

// pollProviderDeviceToken polls until a token arrives and maps the deviceflow
// package result onto the in-package result shape.
func pollProviderDeviceToken(spec deviceFlowSpec, code string, expiresIn int, verifier string) (*deviceLoginResult, error) {
	res, err := deviceflow.Poll(context.Background(), OAuthHTTPClient(15*time.Second), spec, &deviceflow.Initiation{
		Code: code, ExpiresIn: expiresIn, Verifier: verifier,
	})
	if err != nil {
		return nil, err
	}
	return &deviceLoginResult{
		token: res.Token, refreshToken: res.RefreshToken, email: res.Email, accountID: res.AccountID,
		orgID: res.OrgID, orgName: res.OrgName, userID: res.UserID, name: res.Name,
		userType: res.UserType, deviceID: res.DeviceID, expiresAtMs: res.ExpiresAtMs,
		enterpriseID: res.EnterpriseID, departmentInfo: res.DepartmentInfo, domain: res.Domain,
		exchangedToken: res.ExchangedToken, exchangedExpMs: res.ExchangedExpMs,
	}, nil
}

// updateConnectionPSD 按 id 合并写 ProviderSpecificData（调用方无需持锁）。
func updateConnectionPSD(id string, kv map[string]string) {
	LoadConnections()
	ConnectionsMu.Lock()
	defer ConnectionsMu.Unlock()
	for _, c := range connections {
		if c.ID == id {
			if c.ProviderSpecificData == nil {
				c.ProviderSpecificData = map[string]string{}
			}
			for k, v := range kv {
				c.ProviderSpecificData[k] = v
			}
			saveConnectionsLocked()
			return
		}
	}
}

// connectionBearer 派发/测试用：默认 OAuth access token；带二段兑换的（Copilot）
// 优先用短期作业票，临期自动重兑换并回存。
func copyStoredConnection(conn *Connection) {
	ConnectionsMu.Lock()
	defer ConnectionsMu.Unlock()
	for _, stored := range connections {
		if stored.ID == conn.ID {
			conn.AccessToken, conn.RefreshToken, conn.ExpiresAt = stored.AccessToken, stored.RefreshToken, stored.ExpiresAt
			if conn.ProviderSpecificData == nil {
				conn.ProviderSpecificData = map[string]string{}
			}
			for k, v := range stored.ProviderSpecificData {
				conn.ProviderSpecificData[k] = v
			}
			return
		}
	}
}

func saveRefreshedConnection(id, accessToken, refreshToken string, expiresAt int64) {
	ConnectionsMu.Lock()
	for _, stored := range connections {
		if stored.ID != id {
			continue
		}
		stored.AccessToken = accessToken
		sum := sha256.Sum256([]byte(accessToken))
		if stored.ProviderSpecificData == nil {
			stored.ProviderSpecificData = map[string]string{}
		}
		stored.ProviderSpecificData["tokenFp"] = hex.EncodeToString(sum[:])[:12]
		if refreshToken != "" {
			stored.RefreshToken = refreshToken
		}
		stored.ExpiresAt = expiresAt
		stored.Status = "active"
		break
	}
	saveConnectionsLocked()
	ConnectionsMu.Unlock()
}

// refreshRFC8628Connection performs a standard OAuth refresh via deviceflow and
// persists the new tokens. Concurrent callers for one connection serialize and
// re-check after the lock, so a rotated refresh token is never replayed.
func refreshRFC8628Connection(conn *Connection, spec deviceFlowSpec) bool {
	lock := connectionRefreshLock(conn.ID)
	lock.Lock()
	defer lock.Unlock()

	copyStoredConnection(conn)
	if conn.RefreshToken == "" {
		return false
	}
	if conn.ExpiresAt == 0 || conn.ExpiresAt > time.Now().Add(time.Minute).UnixMilli() {
		return true
	}
	at, rt, expMs, ok := deviceflow.RefreshRFC8628WithMetadata(
		context.Background(), OAuthHTTPClient(15*time.Second), spec, conn.RefreshToken, conn.ExpiresAt, conn.ProviderSpecificData)
	if !ok {
		return false
	}
	saveRefreshedConnection(conn.ID, at, rt, expMs)
	conn.AccessToken = at
	if rt != "" {
		conn.RefreshToken = rt
	}
	conn.ExpiresAt = expMs
	return true
}

// refreshStatePollConnection refreshes a CodeBuddy-family token with its
// X-Refresh-Token exchange. It uses the same per-connection lock.
func refreshStatePollConnection(conn *Connection, spec deviceFlowSpec) bool {
	if spec.RefreshMode != "codebuddy" || spec.RefreshURL == "" {
		return false
	}
	lock := connectionRefreshLock(conn.ID)
	lock.Lock()
	defer lock.Unlock()

	copyStoredConnection(conn)
	if conn.RefreshToken == "" {
		return false
	}
	if conn.ExpiresAt == 0 || conn.ExpiresAt > time.Now().Add(5*time.Minute).UnixMilli() {
		return true
	}
	at, rt, expMs, ok := deviceflow.RefreshCodeBuddy(
		context.Background(), OAuthHTTPClient(15*time.Second), spec, conn.RefreshToken)
	if !ok {
		return false
	}
	saveRefreshedConnection(conn.ID, at, rt, expMs)
	conn.AccessToken = at
	if rt != "" {
		conn.RefreshToken = rt
	}
	conn.ExpiresAt = expMs
	return true
}

// ProviderRequestHeaders returns the provider-specific identity headers for a
// bound connection. Catalogue reads, probes and inference all use this one
// source, so a provider cannot see a different client identity on one path.
func ProviderRequestHeaders(conn *Connection, spec deviceFlowSpec) map[string]string {
	if conn == nil {
		return nil
	}
	deviceID := conn.ProviderSpecificData["deviceId"]
	headers := deviceflow.ExpandHeaders(spec.RequestHeaders, deviceflow.RequestHeaderVars(spec, deviceID, conn.ProviderSpecificData))
	if headers == nil {
		headers = map[string]string{}
	}
	if spec.OrgHeader != "" && conn.ProviderSpecificData["orgId"] != "" {
		headers[spec.OrgHeader] = conn.ProviderSpecificData["orgId"]
	}
	if spec.Platform == "workbuddy" {
		// Unresolved template variables mean the connection predates the
		// account profile; treat them as absent instead of sending a literal.
		for _, key := range []string{"X-User-Id", "X-Enterprise-Id", "X-Domain"} {
			if strings.HasPrefix(headers[key], "$") {
				delete(headers, key)
			}
		}
		// Older connections may not have the /login/account profile stored yet.
		// The access token is a JWT for WorkBuddy in practice; fill what it
		// already carries instead of forcing a re-login.
		if headers["X-User-Id"] == "" {
			if uid := deviceflow.TokenClaimValue(conn.AccessToken, "uid", "userId", "user_id", "sub", "account_id"); uid != "" {
				headers["X-User-Id"] = uid
			}
		}
		if headers["X-Enterprise-Id"] == "" {
			if enterprise := deviceflow.TokenClaimValue(conn.AccessToken, "enterpriseId", "enterprise_id", "tenant_id", "org_id"); enterprise != "" {
				headers["X-Enterprise-Id"] = enterprise
			}
		}
		if headers["X-Domain"] == "" {
			if domain := deviceflow.TokenClaimValue(conn.AccessToken, "domain"); domain != "" {
				headers["X-Domain"] = domain
			}
		}
		// The upstream expects either the identity or an explicit "no identity"
		// marker; a missing header is not the same contract.
		if headers["X-User-Id"] == "" {
			headers["X-No-User-Id"] = "true"
		}
		if headers["X-Enterprise-Id"] == "" {
			headers["X-No-Enterprise-Id"] = "true"
		}
		if headers["X-Domain"] == "" {
			headers["X-No-Department-Info"] = "true"
		}
	}
	return headers
}

func refreshQoderDeviceConnection(conn *Connection, spec deviceFlowSpec) bool {
	if conn == nil || spec.RefreshURL == "" || conn.RefreshToken == "" {
		return false
	}
	qoderRefreshMu.Lock()
	defer qoderRefreshMu.Unlock()

	ConnectionsMu.Lock()
	for _, stored := range connections {
		if stored.ID == conn.ID {
			conn.AccessToken, conn.RefreshToken, conn.ExpiresAt = stored.AccessToken, stored.RefreshToken, stored.ExpiresAt
			break
		}
	}
	ConnectionsMu.Unlock()
	if conn.ExpiresAt > 0 && time.Now().UnixMilli() < conn.ExpiresAt-5*60_000 {
		return true
	}
	if !strings.HasPrefix(conn.RefreshToken, "drt-") {
		return false
	}

	accessToken, refreshToken, expiresAt, ok := deviceflow.RefreshQoder(
		context.Background(), OAuthHTTPClient(15*time.Second), spec, conn.RefreshToken)
	if !ok {
		return false
	}
	ConnectionsMu.Lock()
	for _, stored := range connections {
		if stored.ID == conn.ID {
			stored.AccessToken, stored.RefreshToken, stored.ExpiresAt, stored.Status = accessToken, refreshToken, expiresAt, "active"
			break
		}
	}
	saveConnectionsLocked()
	ConnectionsMu.Unlock()
	conn.AccessToken, conn.RefreshToken, conn.ExpiresAt = accessToken, refreshToken, expiresAt
	return true
}

func restoreQoderDeviceConnection(conn *Connection) string {
	if conn == nil || conn.ProviderSpecificData == nil {
		return ""
	}
	deviceToken := conn.ProviderSpecificData["deviceToken"]
	if deviceToken == "" {
		return ""
	}
	deviceRefresh := conn.ProviderSpecificData["deviceRefreshToken"]
	deviceExpiresAt, _ := strconv.ParseInt(conn.ProviderSpecificData["deviceExpiresAt"], 10, 64)
	ConnectionsMu.Lock()
	for _, stored := range connections {
		if stored.ID != conn.ID {
			continue
		}
		stored.AccessToken, stored.RefreshToken, stored.ExpiresAt = deviceToken, deviceRefresh, deviceExpiresAt
		delete(stored.ProviderSpecificData, "deviceToken")
		delete(stored.ProviderSpecificData, "deviceRefreshToken")
		delete(stored.ProviderSpecificData, "deviceExpiresAt")
		break
	}
	saveConnectionsLocked()
	ConnectionsMu.Unlock()
	conn.AccessToken, conn.RefreshToken, conn.ExpiresAt = deviceToken, deviceRefresh, deviceExpiresAt
	return deviceToken
}

func ConnectionBearer(conn *Connection, spec deviceFlowSpec) string {
	if spec.Mode == "qoder" && strings.HasPrefix(conn.AccessToken, "jt-") {
		if token := restoreQoderDeviceConnection(conn); token != "" {
			return token
		}
	}
	if spec.Mode == "qoder" && strings.HasPrefix(conn.RefreshToken, "drt-") &&
		conn.ExpiresAt > 0 && time.Now().UnixMilli() >= conn.ExpiresAt-5*60_000 {
		if refreshQoderDeviceConnection(conn, spec) {
			return conn.AccessToken
		}
	}
	if spec.RefreshMode == "codebuddy" && conn.RefreshToken != "" &&
		conn.ExpiresAt > 0 && time.Now().UnixMilli() >= conn.ExpiresAt-5*60_000 {
		if refreshStatePollConnection(conn, spec) {
			return conn.AccessToken
		}
	}
	if spec.Mode == "rfc8628" && conn.RefreshToken != "" &&
		conn.ExpiresAt > 0 && time.Now().UnixMilli() >= conn.ExpiresAt-60_000 {
		if refreshRFC8628Connection(conn, spec) {
			ConnectionsMu.Lock()
			var fresh string
			for _, c := range connections {
				if c.ID == conn.ID {
					fresh = c.AccessToken
					break
				}
			}
			ConnectionsMu.Unlock()
			if fresh != "" {
				return fresh
			}
		}
	}
	if spec.ExchangeURL == "" {
		return conn.AccessToken
	}
	exp, _ := strconv.ParseInt(conn.ProviderSpecificData["exchangedExp"], 10, 64)
	if t := conn.ProviderSpecificData["exchangedToken"]; t != "" && time.Now().UnixMilli() < exp-30_000 {
		return t
	}
	if t, expMs, err := exchangeJobToken(spec, conn.AccessToken); err == nil {
		updateConnectionPSD(conn.ID, map[string]string{"exchangedToken": t, "exchangedExp": fmt.Sprintf("%d", expMs)})
		return t
	}
	return conn.AccessToken // 兑换失败让上游 401 → reauth 标记兜底
}

// ImportConnectionToken 单条粘贴 token 的共享语义（单条导入与批量导入共用）：
// trim 后校验，走 provider+email（无 email 时 token 指纹）去重，落 orgId。
func ImportConnectionToken(provider, accessToken, email, orgID string) (*Connection, error) {
	provider = strings.TrimSpace(provider)
	accessToken = strings.TrimSpace(accessToken)
	email = strings.TrimSpace(email)
	orgID = strings.TrimSpace(orgID)
	if provider == "" || accessToken == "" {
		return nil, fmt.Errorf("provider and accessToken required")
	}
	conn := UpsertConnection(&Connection{
		Provider: provider, AuthType: "import_token", Email: email,
		AccessToken: accessToken, Status: "active",
	})
	if orgID != "" {
		ConnectionsMu.Lock()
		conn.ProviderSpecificData["orgId"] = orgID
		saveConnectionsLocked()
		ConnectionsMu.Unlock()
	}
	return conn, nil
}
