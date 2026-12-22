package admin

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"routenest/internal/adminauth"
)

func noopAdminHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestAdminRouteRegistryRequiresPermissionAndCSRFPolicy(t *testing.T) {
	registry := newAdminRouteRegistry()
	tests := []adminRouteDefinition{
		{Method: http.MethodGet, Path: "/admin/api/config", CSRF: csrfSafe, Handler: noopAdminHandler()},
		{Method: http.MethodPost, Path: "/admin/api/config", Permissions: []adminauth.Permission{adminauth.PermissionProviderWrite}, Handler: noopAdminHandler()},
		{Method: http.MethodPost, Path: "/admin/api/login", Public: true, CSRF: csrfSession, Handler: noopAdminHandler()},
	}
	for _, def := range tests {
		if err := registry.Handle(def); err == nil {
			t.Fatalf("Handle(%+v) succeeded", def)
		}
	}
}

func TestAdminRouteRegistryRejectsDuplicates(t *testing.T) {
	registry := newAdminRouteRegistry()
	def := adminRouteDefinition{
		Method:      http.MethodGet,
		Path:        "/admin/api/config",
		Permissions: []adminauth.Permission{adminauth.PermissionView},
		CSRF:        csrfSafe,
		Handler:     noopAdminHandler(),
	}
	if err := registry.Handle(def); err != nil {
		t.Fatal(err)
	}
	if err := registry.Handle(def); err == nil {
		t.Fatal("duplicate route succeeded")
	}
}

func TestAdminRouteRegistryUsesMethodSpecificServeMuxPatterns(t *testing.T) {
	registry := newAdminRouteRegistry()
	registry.MustHandle(adminRouteDefinition{
		Method:      http.MethodGet,
		Path:        "/admin/api/config",
		Permissions: []adminauth.Permission{adminauth.PermissionView},
		CSRF:        csrfSafe,
		Handler:     noopAdminHandler(),
	})

	rec := httptest.NewRecorder()
	registry.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/config", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("GET status = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	registry.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/api/config", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != http.MethodGet+", "+http.MethodHead {
		t.Fatalf("Allow = %q", got)
	}
	if _, ok := registry.Policy(http.MethodHead, "/admin/api/config"); !ok {
		t.Fatal("HEAD must inherit the GET security policy")
	}
}

func TestAdminRouteRegistryPolicyIsDefensiveCopy(t *testing.T) {
	registry := newAdminRouteRegistry()
	registry.MustHandle(adminRouteDefinition{
		Method:      http.MethodDelete,
		Path:        "/admin/api/accounts",
		Permissions: []adminauth.Permission{adminauth.PermissionCredentialWrite, adminauth.PermissionDangerousExecute},
		CSRF:        csrfSession,
		Handler:     noopAdminHandler(),
	})
	policy, ok := registry.Policy(http.MethodDelete, "/admin/api/accounts")
	if !ok {
		t.Fatal("policy missing")
	}
	policy.Permissions[0] = adminauth.PermissionView
	again, _ := registry.Policy(http.MethodDelete, "/admin/api/accounts")
	want := []adminauth.Permission{adminauth.PermissionCredentialWrite, adminauth.PermissionDangerousExecute}
	if !reflect.DeepEqual(again.Permissions, want) {
		t.Fatalf("permissions = %v, want %v", again.Permissions, want)
	}
}

func TestDeleteAllAccountsRequiresCredentialDangerousAndCSRF(t *testing.T) {
	registry := newAdminRouteRegistry()
	registerAccountsRoutes(registry)
	policy, ok := registry.Policy(http.MethodPost, "/admin/api/accounts/delete-all")
	if !ok {
		t.Fatal("delete-all policy missing")
	}
	want := []adminauth.Permission{adminauth.PermissionCredentialWrite, adminauth.PermissionDangerousExecute}
	if policy.CSRF != csrfSession || !reflect.DeepEqual(policy.Permissions, want) {
		t.Fatalf("policy = %+v, want CSRF session and permissions %v", policy, want)
	}
}

func TestRoutingPreviewRequiresViewAndSessionCSRF(t *testing.T) {
	registry := newAdminRouteRegistry()
	registerProviderSystemRoutes(registry)
	policy, ok := registry.Policy(http.MethodPost, "/admin/api/routing/preview")
	if !ok {
		t.Fatal("routing preview policy missing")
	}
	if policy.Public || policy.CSRF != csrfSession || !reflect.DeepEqual(policy.Permissions, []adminauth.Permission{adminauth.PermissionView}) {
		t.Fatalf("policy = %+v", policy)
	}
	if methods := registry.AllowedMethods("/admin/api/routing/preview"); !reflect.DeepEqual(methods, []string{http.MethodPost}) {
		t.Fatalf("allowed methods = %v", methods)
	}
}

func TestProviderFamilyMigrationRoutesUseReadAndWritePermissions(t *testing.T) {
	registry := newAdminRouteRegistry()
	registerProviderSystemRoutes(registry)
	preview, ok := registry.Policy(http.MethodGet, "/admin/api/provider-families/migration")
	if !ok || preview.Public || preview.CSRF != csrfSafe || !reflect.DeepEqual(preview.Permissions, []adminauth.Permission{adminauth.PermissionView}) {
		t.Fatalf("migration preview policy = %+v, exists=%v", preview, ok)
	}
	apply, ok := registry.Policy(http.MethodPost, "/admin/api/provider-families/migration/apply")
	if !ok || apply.Public || apply.CSRF != csrfSession || !reflect.DeepEqual(apply.Permissions, []adminauth.Permission{adminauth.PermissionProviderWrite}) {
		t.Fatalf("migration apply policy = %+v, exists=%v", apply, ok)
	}
}

func TestGatewayDiagnosticsRequiresViewOnly(t *testing.T) {
	registry := newAdminRouteRegistry()
	registerObservabilityRoutes(registry)
	policy, ok := registry.Policy(http.MethodGet, "/admin/api/diagnostics")
	if !ok {
		t.Fatal("gateway diagnostics policy missing")
	}
	if policy.Public || policy.CSRF != csrfSafe || !reflect.DeepEqual(policy.Permissions, []adminauth.Permission{adminauth.PermissionView}) {
		t.Fatalf("policy = %+v", policy)
	}
	if methods := registry.AllowedMethods("/admin/api/diagnostics"); !reflect.DeepEqual(methods, []string{http.MethodGet}) {
		t.Fatalf("allowed methods = %v", methods)
	}
}

func TestKeyDeletionRequiresCredentialDangerousAndCSRF(t *testing.T) {
	registry := newAdminRouteRegistry()
	registerKeysRoutes(registry)
	policy, ok := registry.Policy(http.MethodPost, "/admin/api/keys/delete")
	if !ok {
		t.Fatal("key delete policy missing")
	}
	want := []adminauth.Permission{adminauth.PermissionCredentialWrite, adminauth.PermissionDangerousExecute}
	if policy.CSRF != csrfSession || !reflect.DeepEqual(policy.Permissions, want) {
		t.Fatalf("policy = %+v, want CSRF session and permissions %v", policy, want)
	}
}

func TestConfigRoutesSeparateProviderAndSecurityPermissions(t *testing.T) {
	registry := newAdminRouteRegistry()
	registerConfigRoutes(registry)
	tests := []struct {
		method string
		path   string
		want   []adminauth.Permission
	}{
		{http.MethodGet, "/admin/api/config", []adminauth.Permission{adminauth.PermissionProviderWrite}},
		{http.MethodPost, "/admin/api/config/update", []adminauth.Permission{adminauth.PermissionProviderWrite}},
		{http.MethodPost, "/admin/api/config/listener", []adminauth.Permission{adminauth.PermissionSecurityWrite}},
		{http.MethodGet, "/admin/api/listener-operation", []adminauth.Permission{adminauth.PermissionSecurityWrite}},
	}
	for _, tt := range tests {
		policy, ok := registry.Policy(tt.method, tt.path)
		if !ok {
			t.Fatalf("policy missing for %s %s", tt.method, tt.path)
		}
		if !reflect.DeepEqual(policy.Permissions, tt.want) {
			t.Errorf("%s %s permissions = %v, want %v", tt.method, tt.path, policy.Permissions, tt.want)
		}
	}
}

func TestAdminRouteRegistryAllowsOnlyExactProtocolExemptions(t *testing.T) {
	registry := newAdminRouteRegistry()
	for _, def := range []adminRouteDefinition{
		{Method: http.MethodPost, Path: "/admin/api/login", Public: true, CSRF: csrfLocalEntry, Handler: noopAdminHandler()},
		{Method: http.MethodPost, Path: "/admin/api/auth/oidc/start", Public: true, CSRF: csrfSSOStart, Handler: noopAdminHandler()},
		{Method: http.MethodPost, Path: "/admin/api/auth/saml/start", Public: true, CSRF: csrfSSOStart, Handler: noopAdminHandler()},
		{Method: http.MethodGet, Path: "/admin/api/auth/oidc/callback", Public: true, CSRF: csrfOIDCCallback, Handler: noopAdminHandler()},
		{Method: http.MethodPost, Path: "/admin/api/auth/saml/acs", Public: true, CSRF: csrfSAMLACS, Handler: noopAdminHandler()},
	} {
		if err := registry.Handle(def); err != nil {
			t.Fatalf("valid exemption rejected: %v", err)
		}
	}
	bad := adminRouteDefinition{Method: http.MethodPost, Path: "/admin/api/sso/import", Public: true, CSRF: csrfSAMLACS, Handler: noopAdminHandler()}
	if err := registry.Handle(bad); err == nil {
		t.Fatal("Cline SSO import must not qualify as a SAML ACS exemption")
	}
}
