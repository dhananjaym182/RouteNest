// Package deviceflow implements provider device-code login strategies.
//
// It is deliberately free of project persistence: callers initiate a flow,
// poll it, and persist the returned Result through their own store. The package
// only performs HTTP against upstream authentication endpoints.
package deviceflow

// Spec describes the endpoints and field differences for one provider's
// device-code login. The data-driven shape keeps new providers to a new entry
// rather than a new control flow.
type Spec struct {
	InitiateURL   string // kilo: POST JSON empty body -> code / verificationUrl / expiresIn
	PollURLBase   string // kilo: GET {base}/{code}: 202 pending / 403 denied / 410 expired / 200+approved -> token
	ProfileURL    string // optional: GET bearer, fills in account info
	EmailPath     string // JSON path to email in ProfileURL response, e.g. "email"
	UserIDPath    string
	NamePath      string
	UserTypePath  string
	OrgIDPath     string // JSON path to organization id, e.g. "organizations.0.id"
	OrgNamePath   string
	OrgHeader     string // when set, injects OrgIDPath as a dynamic request header (Kilo: X-Kilocode-OrganizationID)
	ModelsTestURL string // connectivity/probe endpoint (bearer + OrgHeader)
	IntervalSec   int    // poll interval (default 3)

	// rfc8628 mode (GitHub / Qwen Portal / Kimi): POST form authorization + poll, error field carries state.
	Mode          string // "" | "kilo" | "rfc8628" | "state-poll" | "qoder"
	TokenURL      string // rfc8628/state-poll/qoder poll endpoint
	ClientID      string
	Scope         string
	PKCE          bool   // authorization request carries code_challenge(S256); poll carries code_verifier
	UserCodeField string // user-code field name (default "user_code"; "code" for kilo)

	// AuthHeaders are sent on device-authorization and token-poll requests.
	// Values support $deviceId, $requestId and the device identity placeholders.
	AuthHeaders map[string]string
	// RequestHeaders are sent on provider catalogue and inference requests for
	// this login flow. Values support $deviceId, $requestId, $conversationId and
	// the device identity placeholders.
	RequestHeaders map[string]string
	// ExchangeHeaders are sent on the optional second token exchange.
	ExchangeHeaders map[string]string
	// GenerateDeviceID creates a stable per-login device id and exposes it as
	// $deviceId in AuthHeaders/RequestHeaders.
	GenerateDeviceID bool
	// RefreshMode selects the refresh exchange: empty/"rfc8628" uses TokenURL,
	// "codebuddy" uses RefreshURL with the CodeBuddy refresh headers.
	RefreshMode string
	// RefreshHeaders are sent on a "codebuddy" refresh. Values support $host
	// and the request placeholders.
	RefreshHeaders map[string]string

	// state-poll mode (CodeBuddy family): POST {StateURL}?platform= -> {code:0,data:{state,authUrl}};
	// GET {TokenURL}?state= poll, code 11217=pending / code 0 + data.accessToken=success.
	StateURL  string
	Platform  string
	UserAgent string

	// qoder mode: locally generated PKCE, nonce and machine_id; the browser opens
	// {LoginURL}?challenge=&challenge_method=S256&machine_id=&nonce=&client_id=;
	// polling is GET {TokenURL}?nonce=&verifier=&challenge_method=S256.
	LoginURL      string
	RefreshURL    string
	NonceStyle    string // empty uses dashed UUID; "hex" removes dashes
	RedirectURI   string
	PollUserAgent string

	// Optional second exchange: login token -> short-lived job token (GitHub: OAuth token -> copilot job token).
	ExchangeURL       string
	ExchangeTokenPath string
	ExchangeExpPath   string
}

// Specs returns the built-in provider flow specs. Callers own the returned map
// and may register additional flows (tests do this); built-in entries are
// copied so mutations cannot affect another caller.
func Specs() map[string]Spec {
	out := make(map[string]Spec, len(builtinSpecs))
	for k, v := range builtinSpecs {
		out[k] = cloneSpec(v)
	}
	return out
}

func cloneHeaders(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneSpec(in Spec) Spec {
	in.AuthHeaders = cloneHeaders(in.AuthHeaders)
	in.RequestHeaders = cloneHeaders(in.RequestHeaders)
	in.ExchangeHeaders = cloneHeaders(in.ExchangeHeaders)
	in.RefreshHeaders = cloneHeaders(in.RefreshHeaders)
	return in
}

// codebuddyRequestHeaders returns the plugin identity headers the CodeBuddy
// family gates on before it reaches the model. The gateway rejects requests
// without its request/conversation identifiers as "request illegal".
func codebuddyRequestHeaders(ideType string) map[string]string {
	return map[string]string{
		"User-Agent":                "$userAgent",
		"X-Product":                 "SaaS",
		"X-IDE-Type":                ideType,
		"X-IDE-Name":                ideType,
		"x-requested-with":          "XMLHttpRequest",
		"x-codebuddy-request":       "1",
		"X-Request-ID":              "$requestId",
		"X-Conversation-ID":         "$conversationId",
		"X-Conversation-Request-ID": "$requestId",
		"X-Conversation-Message-ID": "$requestId",
	}
}

// workbuddyRequestHeaders mirrors the WorkBuddy global chat identity: the
// service resolves the account by these headers, not only by the bearer token.
// Identity values are bound from the connection's ProviderSpecificData.
func workbuddyRequestHeaders() map[string]string {
	return map[string]string{
		"User-Agent":                "WorkBuddy/5.5.2 WorkBuddy AI/5.5.2",
		"Accept":                    "application/json, text/event-stream",
		"Accept-Language":           "en-US",
		"Origin":                    "https://www.workbuddy.ai",
		"Referer":                   "https://www.workbuddy.ai/",
		"X-CodeBuddy-Request":       "1",
		"X-Agent-Purpose":           "conversation",
		"X-Requested-With":          "XMLHttpRequest",
		"X-Product":                 "SaaS",
		"X-Request-ID":              "$requestId",
		"X-Conversation-ID":         "$conversationId",
		"X-Conversation-Request-ID": "$requestId",
		"X-Conversation-Message-ID": "$requestId",
		"X-User-Id":                 "$userId",
		"X-Enterprise-Id":           "$enterpriseId",
		"X-Domain":                  "$domain",
	}
}

func codebuddyRefreshHeaders() map[string]string {
	return map[string]string{
		"Content-Type":          "application/json",
		"Accept":                "application/json",
		"User-Agent":            "$userAgent",
		"X-Requested-With":      "XMLHttpRequest",
		"X-Domain":              "$host",
		"X-Refresh-Token":       "$refreshToken",
		"X-Auth-Refresh-Source": "plugin",
		"X-Product":             "SaaS",
	}
}

var builtinSpecs = map[string]Spec{
	"kilocode": {
		InitiateURL:   "https://api.kilo.ai/api/device-auth/codes",
		PollURLBase:   "https://api.kilo.ai/api/device-auth/codes",
		ProfileURL:    "https://api.kilo.ai/api/profile",
		EmailPath:     "email",
		OrgIDPath:     "organizations.0.id",
		OrgHeader:     "X-Kilocode-OrganizationID",
		ModelsTestURL: "https://api.kilo.ai/api/gateway/models",
		IntervalSec:   3,
	},
	"github": {
		Mode:              "rfc8628",
		InitiateURL:       "https://github.com/login/device/code",
		TokenURL:          "https://github.com/login/oauth/access_token",
		ClientID:          "Iv1.b507a08c87ecfe98",
		Scope:             "read:user",
		ProfileURL:        "https://api.github.com/user",
		EmailPath:         "login",
		ModelsTestURL:     "https://api.githubcopilot.com/models",
		ExchangeURL:       "https://api.github.com/copilot_internal/v2/token",
		ExchangeTokenPath: "token",
		ExchangeExpPath:   "expires_at",
		IntervalSec:       5,
		RequestHeaders: map[string]string{
			"copilot-integration-id":              "vscode-chat",
			"editor-version":                      "vscode/1.110.0",
			"editor-plugin-version":               "copilot-chat/0.38.0",
			"user-agent":                          "GitHubCopilotChat/0.38.0",
			"openai-intent":                       "conversation-panel",
			"x-github-api-version":                "2025-04-01",
			"x-vscode-user-agent-library-version": "electron-fetch",
			"X-Initiator":                         "user",
			"x-request-id":                        "$requestId",
		},
		ExchangeHeaders: map[string]string{
			"user-agent":            "GitHubCopilotChat/0.38.0",
			"editor-version":        "vscode/1.110.0",
			"editor-plugin-version": "copilot-chat/0.38.0",
			"x-github-api-version":  "2025-04-01",
		},
	},
	"qwen": {
		Mode:          "rfc8628",
		InitiateURL:   "https://chat.qwen.ai/api/v1/oauth2/device/code",
		TokenURL:      "https://chat.qwen.ai/api/v1/oauth2/token",
		ClientID:      "f0304373b74a44d2b584a3fb70ca9e56",
		Scope:         "openid profile email model.completion",
		PKCE:          true,
		ModelsTestURL: "",
		IntervalSec:   3,
	},
	"kimi-coding": {
		Mode:             "rfc8628",
		InitiateURL:      "https://auth.kimi.com/api/oauth/device_authorization",
		TokenURL:         "https://auth.kimi.com/api/oauth/token",
		ClientID:         "17e5f671-d194-4dfb-9706-5516cb48c098",
		ModelsTestURL:    "https://api.kimi.com/coding/v1/models",
		IntervalSec:      5,
		GenerateDeviceID: true,
		AuthHeaders: map[string]string{
			"X-Msh-Platform":     "RouteNest",
			"X-Msh-Version":      "$appVersion",
			"X-Msh-Device-Name":  "$deviceName",
			"X-Msh-Device-Model": "$deviceModel",
			"X-Msh-Device-Id":    "$deviceId",
		},
		RequestHeaders: map[string]string{
			"X-Msh-Platform":     "RouteNest",
			"X-Msh-Version":      "$appVersion",
			"X-Msh-Device-Name":  "$deviceName",
			"X-Msh-Device-Model": "$deviceModel",
			"X-Msh-Device-Id":    "$deviceId",
		},
	},
	"codebuddy-cn": {
		Mode:           "state-poll",
		StateURL:       "https://copilot.tencent.com/v2/plugin/auth/state",
		TokenURL:       "https://copilot.tencent.com/v2/plugin/auth/token",
		RefreshURL:     "https://copilot.tencent.com/v2/plugin/auth/token/refresh",
		RefreshMode:    "codebuddy",
		Platform:       "CLI",
		UserAgent:      "CLI/2.63.2 CodeBuddy/2.63.2",
		ModelsTestURL:  "",
		IntervalSec:    5,
		RequestHeaders: codebuddyRequestHeaders("CLI"),
		RefreshHeaders: codebuddyRefreshHeaders(),
	},
	"codebuddy-intl": {
		Mode:           "state-poll",
		StateURL:       "https://www.codebuddy.ai/v2/plugin/auth/state",
		TokenURL:       "https://www.codebuddy.ai/v2/plugin/auth/token",
		RefreshURL:     "https://www.codebuddy.ai/v2/plugin/auth/token/refresh",
		RefreshMode:    "codebuddy",
		Platform:       "ide",
		UserAgent:      "IDE/2.63.2 CodeBuddy/2.63.2",
		ModelsTestURL:  "",
		IntervalSec:    5,
		RequestHeaders: codebuddyRequestHeaders("IDE"),
		RefreshHeaders: codebuddyRefreshHeaders(),
	},
	"workbuddy": {
		Mode:           "state-poll",
		StateURL:       "https://www.workbuddy.ai/v2/plugin/auth/state",
		TokenURL:       "https://www.workbuddy.ai/v2/plugin/auth/token",
		RefreshURL:     "https://www.workbuddy.ai/v2/plugin/auth/token/refresh",
		RefreshMode:    "codebuddy",
		Platform:       "workbuddy",
		UserAgent:      "CLI/2.63.2 WorkBuddy/2.63.2",
		ModelsTestURL:  "",
		IntervalSec:    5,
		RequestHeaders: workbuddyRequestHeaders(),
		RefreshHeaders: codebuddyRefreshHeaders(),
	},
	"qoder": {
		Mode:          "qoder",
		LoginURL:      "https://qoder.com/device/selectAccounts",
		TokenURL:      "https://openapi.qoder.sh/api/v1/deviceToken/poll",
		RefreshURL:    "https://openapi.qoder.sh/api/v1/deviceToken/refresh",
		ClientID:      "e883ade2-e6e3-4d6d-adf7-f92ceff5fdcb",
		NonceStyle:    "hex",
		ProfileURL:    "https://openapi.qoder.sh/api/v1/userinfo",
		EmailPath:     "email",
		UserIDPath:    "id",
		NamePath:      "name",
		UserTypePath:  "user_type",
		OrgIDPath:     "organization_id",
		OrgNamePath:   "organization_name",
		ModelsTestURL: "https://openapi.qoder.sh/api/v1/userinfo",
		UserAgent:     "Qoder/1.1.75",
		PollUserAgent: "QoderWork",
		IntervalSec:   2,
	},
	"qoder-cn": {
		Mode:          "qoder",
		LoginURL:      "https://qoder.com.cn/device/selectAccounts",
		TokenURL:      "https://openapi.qoder.com.cn/api/v1/deviceToken/poll",
		RefreshURL:    "https://openapi.qoder.com.cn/api/v1/deviceToken/refresh",
		ClientID:      "1c5e33e1-364d-4ce6-b02c-acaa81274a5c",
		RedirectURI:   "qoder-work-cn://",
		ProfileURL:    "https://openapi.qoder.com.cn/api/v1/userinfo",
		EmailPath:     "email",
		UserIDPath:    "id",
		NamePath:      "name",
		UserTypePath:  "user_type",
		OrgIDPath:     "organization_id",
		OrgNamePath:   "organization_name",
		ModelsTestURL: "https://openapi.qoder.com.cn/api/v1/userinfo",
		UserAgent:     "QoderWork/1.1.75",
		PollUserAgent: "QoderWork",
		IntervalSec:   2,
	},
}
