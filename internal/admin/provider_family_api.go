package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"routenest/internal/domain"
	"routenest/internal/httpx"
	"routenest/internal/i18n"
	"routenest/internal/providers"
)

const maxProviderFamilyMigrationBody = 1 << 20

// GET /admin/api/provider-families/migration
func handleProviderFamilyMigration(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	preview, err := providers.PreviewProviderFamilyMigration()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: preview})
}

// POST /admin/api/provider-families/migration/apply
func handleProviderFamilyMigrationApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.WriteAPI(w, http.StatusMethodNotAllowed, httpx.Response{Error: i18n.TAPI(r, "method_not_allowed")})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxProviderFamilyMigrationBody)
	defer r.Body.Close()
	var choices providers.ProviderFamilyMigrationChoices
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&choices); err != nil {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: "invalid_json"})
		return
	}
	if err := ensureJSONEOF(decoder); err != nil {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: "invalid_json"})
		return
	}
	result, err := providers.ApplyProviderFamilyMigration(choices)
	if err != nil {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: err.Error()})
		return
	}
	// Defense in depth: the migration response only serializes identity and
	// offering facts, but keep the API's intended redaction contract explicit.
	if result.ProposedMembership == nil {
		result.ProposedMembership = map[string]domain.ProviderFamilyID{}
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: result})
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
