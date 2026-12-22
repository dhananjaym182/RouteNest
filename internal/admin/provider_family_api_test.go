package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderFamilyMigrationAPIReadAndWriteContracts(t *testing.T) {
	preview := httptest.NewRecorder()
	handleProviderFamilyMigration(preview, httptest.NewRequest(http.MethodGet, "/admin/api/provider-families/migration", nil))
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"dryRun":true`) {
		t.Fatalf("migration preview status/body = %d %s", preview.Code, preview.Body.String())
	}
	for _, secretField := range []string{`"apiKey"`, `"accessToken"`, `"refreshToken"`, `"headers"`} {
		if strings.Contains(preview.Body.String(), secretField) {
			t.Fatalf("migration preview leaked credential-shaped field %s: %s", secretField, preview.Body.String())
		}
	}

	wrongMethod := httptest.NewRecorder()
	handleProviderFamilyMigration(wrongMethod, httptest.NewRequest(http.MethodPost, "/admin/api/provider-families/migration", nil))
	if wrongMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("preview wrong-method status = %d", wrongMethod.Code)
	}

	invalidJSON := httptest.NewRecorder()
	handleProviderFamilyMigrationApply(invalidJSON, httptest.NewRequest(http.MethodPost, "/admin/api/provider-families/migration/apply", strings.NewReader(`{"unexpected":true}`)))
	if invalidJSON.Code != http.StatusBadRequest {
		t.Fatalf("apply invalid-json status = %d: %s", invalidJSON.Code, invalidJSON.Body.String())
	}

	wrongApplyMethod := httptest.NewRecorder()
	handleProviderFamilyMigrationApply(wrongApplyMethod, httptest.NewRequest(http.MethodGet, "/admin/api/provider-families/migration/apply", nil))
	if wrongApplyMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("apply wrong-method status = %d", wrongApplyMethod.Code)
	}
}
