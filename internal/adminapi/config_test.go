package adminapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	configpkg "routenest/internal/config"
	"routenest/internal/domain"
)

type configFixture struct {
	cfg          *configpkg.Proxy
	defaultModel string
	host         string
	restarted    chan string
	persisted    chan string
}

func newConfigHandler() (*Config, *configFixture) {
	f := &configFixture{
		cfg:          &configpkg.Proxy{Strategy: "round_robin", DispatchMode: configpkg.DispatchModeShadow, Headers: map[string]string{"A": "1"}},
		defaultModel: "m1",
		host:         "127.0.0.1",
		restarted:    make(chan string, 1),
		persisted:    make(chan string, 1),
	}
	h := &Config{
		Proxy: func() *configpkg.Proxy { return f.cfg },
		SetProxy: func(c *configpkg.Proxy) {
			f.cfg = c
		},
		Models: func() []domain.Model {
			return []domain.Model{{ID: "m1"}, {ID: "m2"}}
		},
		DefaultModel:    func() string { return f.defaultModel },
		SetDefaultModel: func(m string) { f.defaultModel = m },
		SetListenHost: func(host string) error {
			f.host = host
			f.persisted <- host
			return nil
		},
		LocalIPs:   func() []string { return []string{"192.168.1.5"} },
		ListenHost: func() string { return f.host },
		ListenPort: func() int { return 8050 },
		EffectiveAdminHost: func(host string) string {
			if host == "" || host == "0.0.0.0" || host == "::" {
				return "localhost"
			}
			return host
		},
		Version: "1.2.3",
		ZenHeaders: func() map[string]string {
			return map[string]string{"Z": "9"}
		},
		PoolPath:    func() string { return "/tmp/pool.json" },
		HasPassword: func() bool { return true },
		RestartListener: func(host string, port int) error {
			f.restarted <- host
			return nil
		},
		AuditListenerChange: func(*http.Request, string, string) error { return nil },
		ListenerOperations:  NewListenerOperationStore(),
		Translate:           func(_ *http.Request, key string) string { return key },
	}
	return h, f
}

func TestConfigGet(t *testing.T) {
	h, _ := newConfigHandler()
	rec := httptest.NewRecorder()
	h.Get(rec, httptest.NewRequest(http.MethodGet, "/admin/api/config", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	data := decodeEnvelope(t, rec).Data.(map[string]any)
	if data["address"] != "127.0.0.1:8050" {
		t.Fatalf("address = %v", data["address"])
	}
	if data["version"] != "1.2.3" || data["defaultModel"] != "m1" {
		t.Fatalf("unexpected data: %v", data)
	}
	if data["dispatchMode"] != "shadow" {
		t.Fatalf("dispatchMode = %v", data["dispatchMode"])
	}
	if data["hasPassword"] != true {
		t.Fatalf("hasPassword = %v", data["hasPassword"])
	}
	if data["poolPath"] != "/tmp/pool.json" {
		t.Fatalf("poolPath = %v", data["poolPath"])
	}
	ips := data["localIPs"].([]any)
	if len(ips) != 1 || ips[0] != "192.168.1.5" {
		t.Fatalf("localIPs = %v", data["localIPs"])
	}
}

func TestConfigGetFormatsIPv6Address(t *testing.T) {
	h, fixture := newConfigHandler()
	fixture.host = "::1"
	recorder := httptest.NewRecorder()
	h.Get(recorder, httptest.NewRequest(http.MethodGet, "/admin/api/config", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	data := decodeEnvelope(t, recorder).Data.(map[string]any)
	if data["address"] != "[::1]:8050" {
		t.Fatalf("IPv6 address = %v", data["address"])
	}
}

func TestConfigUpdateRejectsInvalidStrategy(t *testing.T) {
	h, _ := newConfigHandler()
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(`{"strategy":"bogus"}`)))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if resp := decodeEnvelope(t, rec); resp.Error != "invalid_strategy" {
		t.Fatalf("error = %q", resp.Error)
	}
}

func TestConfigRejectsOversizedBodies(t *testing.T) {
	h, _ := newConfigHandler()
	oversized := `{"strategy":"` + strings.Repeat("x", maxAdminConfigBodyBytes) + `"}`
	for _, path := range []string{"/admin/api/config/update", "/admin/api/config/listener"} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(oversized))
		if path == "/admin/api/config/update" {
			h.Update(recorder, request)
		} else {
			h.UpdateListener(recorder, request)
		}
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s status = %d, want 413", path, recorder.Code)
		}
	}
}

func TestConfigUpdateRejectsInvalidDispatchMode(t *testing.T) {
	h, f := newConfigHandler()
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(`{"strategy":"fill","dispatchMode":"future"}`)))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if resp := decodeEnvelope(t, rec); resp.Error != "invalid_dispatch_mode" {
		t.Fatalf("error = %q", resp.Error)
	}
	if f.cfg.DispatchMode != configpkg.DispatchModeShadow {
		t.Fatalf("dispatch mode mutated to %q", f.cfg.DispatchMode)
	}
	if f.cfg.Strategy != "round_robin" {
		t.Fatalf("strategy mutated on rejected patch: %q", f.cfg.Strategy)
	}
}

func TestConfigUpdateAppliesPatch(t *testing.T) {
	h, f := newConfigHandler()
	body := `{"strategy":"fill","dispatchMode":"enforce","headers":{"B":"2"},"onlyFree":true}`
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if f.cfg.Strategy != "fill" || f.cfg.DispatchMode != configpkg.DispatchModeEnforce || !f.cfg.OnlyFree {
		t.Fatalf("cfg = %+v", f.cfg)
	}
	data := decodeEnvelope(t, rec).Data.(map[string]any)
	if data["dispatchMode"] != "enforce" {
		t.Fatalf("dispatchMode echo = %v", data["dispatchMode"])
	}
	if f.cfg.Headers["A"] != "1" || f.cfg.Headers["B"] != "2" {
		t.Fatalf("headers = %v", f.cfg.Headers)
	}
}

func TestConfigUpdateModelChainDedupesAndReportsUnverified(t *testing.T) {
	h, f := newConfigHandler()
	body := `{"modelChain":[" m1 ","m2","m1","","unknown/model"]}`
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	want := []string{"m1", "m2", "unknown/model"}
	if len(f.cfg.ModelChain) != len(want) {
		t.Fatalf("chain = %v", f.cfg.ModelChain)
	}
	for i := range want {
		if f.cfg.ModelChain[i] != want[i] {
			t.Fatalf("chain = %v", f.cfg.ModelChain)
		}
	}
	data := decodeEnvelope(t, rec).Data.(map[string]any)
	unverified := data["chainUnverified"].([]any)
	if len(unverified) != 1 || unverified[0] != "unknown/model" {
		t.Fatalf("chainUnverified = %v", unverified)
	}
}

func TestConfigUpdateValidatesDefaultModel(t *testing.T) {
	h, f := newConfigHandler()

	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(`{"defaultModel":"missing"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if resp := decodeEnvelope(t, rec); resp.Error != "invalid_default_model" {
		t.Fatalf("error = %q", resp.Error)
	}

	rec = httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(`{"defaultModel":"m2"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if f.defaultModel != "m2" {
		t.Fatalf("default = %q", f.defaultModel)
	}
}

func TestConfigUpdateRejectsListenerMutation(t *testing.T) {
	h, f := newConfigHandler()
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config/update", strings.NewReader(`{"strategy":"fill","host":"localhost"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if resp := decodeEnvelope(t, rec); resp.Error != "listener_update_requires_security_route" {
		t.Fatalf("error = %q", resp.Error)
	}
	if f.cfg.Strategy != "round_robin" {
		t.Fatalf("provider configuration changed on mixed listener request: %q", f.cfg.Strategy)
	}
}

func TestConfigUpdateListenerValidatesAndRestarts(t *testing.T) {
	h, f := newConfigHandler()

	rec := httptest.NewRecorder()
	h.UpdateListener(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config/listener", strings.NewReader(`{"host":"10.9.9.9"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if resp := decodeEnvelope(t, rec); resp.Error != "invalid_host" {
		t.Fatalf("error = %q", resp.Error)
	}

	rec = httptest.NewRecorder()
	h.UpdateListener(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config/listener", strings.NewReader(`{"host":"localhost"}`)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", rec.Code)
	}
	select {
	case got := <-f.restarted:
		if got != "localhost" {
			t.Fatalf("restarted with %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("listener restart was not triggered")
	}
	select {
	case got := <-f.persisted:
		if got != "localhost" {
			t.Fatalf("persisted host = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("listener host was not persisted")
	}
}

func TestConfigUpdateListenerEscalatesWhenPersistenceAndRollbackFail(t *testing.T) {
	h, fixture := newConfigHandler()
	fixture.persisted = make(chan string, 1)
	restarts := 0
	h.RestartListener = func(string, int) error {
		restarts++
		if restarts == 1 {
			return nil
		}
		return errors.New("rollback bind failed")
	}
	h.SetListenHost = func(string) error { return errors.New("disk unavailable") }
	fatal := make(chan error, 1)
	h.FatalListenerFailure = func(err error) { fatal <- err }

	recorder := httptest.NewRecorder()
	h.UpdateListener(recorder, httptest.NewRequest(http.MethodPost, "/admin/api/config/listener", strings.NewReader(`{"host":"localhost"}`)))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", recorder.Code)
	}
	select {
	case err := <-fatal:
		if !strings.Contains(err.Error(), "rollback failed") || !strings.Contains(err.Error(), "disk unavailable") {
			t.Fatalf("fatal listener error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("fatal listener failure was not escalated")
	}
}

func TestConfigUpdateListenerRejectsMutationWhenAuditFails(t *testing.T) {
	h, fixture := newConfigHandler()
	h.AuditListenerChange = func(*http.Request, string, string) error {
		return errors.New("journal unavailable")
	}

	recorder := httptest.NewRecorder()
	h.UpdateListener(recorder, httptest.NewRequest(http.MethodPost, "/admin/api/config/listener", strings.NewReader(`{"host":"localhost"}`)))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
	select {
	case host := <-fixture.restarted:
		t.Fatalf("listener restarted without durable audit: %q", host)
	default:
	}
	select {
	case host := <-fixture.persisted:
		t.Fatalf("listener host persisted without durable audit: %q", host)
	default:
	}
}

func TestConfigUpdateListenerRejectsProviderFields(t *testing.T) {
	h, f := newConfigHandler()
	recorder := httptest.NewRecorder()
	h.UpdateListener(recorder, httptest.NewRequest(http.MethodPost, "/admin/api/config/listener", strings.NewReader(`{"host":"localhost","strategy":"fill"}`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if f.cfg.Strategy != "round_robin" {
		t.Fatalf("provider configuration changed through listener route: %q", f.cfg.Strategy)
	}
}

func TestConfigUpdateRejectsInvalidJSON(t *testing.T) {
	h, _ := newConfigHandler()
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader("{")))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if resp := decodeEnvelope(t, rec); resp.Error != "invalid_json" {
		t.Fatalf("error = %q", resp.Error)
	}
}

func TestConfigUpdateValidatesContextSaver(t *testing.T) {
	h, f := newConfigHandler()

	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(`{"contextSaver":{"enabled":true,"engine":"headroom","url":"ftp://bad"}}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid URL status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(`{"contextSaver":{"enabled":true,"url":"http://127.0.0.1:8787","minTokens":1024}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if !f.cfg.ContextSaver.Enabled || f.cfg.ContextSaver.URL != "http://127.0.0.1:8787" {
		t.Fatalf("context saver = %+v", f.cfg.ContextSaver)
	}
	if f.cfg.ContextSaver.MinTokens != 1024 || f.cfg.ContextSaver.TimeoutMs != 3000 || f.cfg.ContextSaver.Engine != "native" {
		t.Fatalf("normalized context saver = %+v", f.cfg.ContextSaver)
	}

	// Legacy byte thresholds migrate to tokens (bytes/4) and are cleared.
	rec = httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", strings.NewReader(`{"contextSaver":{"enabled":true,"url":"http://127.0.0.1:8787","minBytes":2048}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if f.cfg.ContextSaver.MinTokens != 512 || f.cfg.ContextSaver.MinBytes != 0 {
		t.Fatalf("legacy context saver not migrated = %+v", f.cfg.ContextSaver)
	}
}

func TestConfigUpdateReturnsProxyPersistenceFailure(t *testing.T) {
	h, f := newConfigHandler()
	wantErr := errors.New("disk full")
	h.SetProxyChecked = func(*configpkg.Proxy) error { return wantErr }
	before := f.cfg.Clone()
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config/update", strings.NewReader(`{"contextSaver":{"enabled":true,"minTokens":128}}`)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	if f.cfg.ContextSaver.Enabled != before.ContextSaver.Enabled {
		t.Fatalf("failed persistence changed live fixture: before=%+v after=%+v", before.ContextSaver, f.cfg.ContextSaver)
	}
}
