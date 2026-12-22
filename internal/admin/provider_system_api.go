package admin

// HTTP adapters for the additive global provider-system views. These endpoints
// project provider instances, credentials, model offerings, runtime
// observations, and egress profiles without replacing the legacy account,
// connection, provider, Zen, proxy, or model endpoints.

import (
	"encoding/json"
	"net/http"
	"sort"

	"routenest/internal/config"
	"routenest/internal/credentials"
	"routenest/internal/domain"
	"routenest/internal/egress"
	"routenest/internal/httpx"
	"routenest/internal/i18n"
	"routenest/internal/providers"
	"routenest/internal/providerstate"
)

func requireGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet {
		return true
	}
	httpx.WriteAPI(w, http.StatusMethodNotAllowed, httpx.Response{Error: i18n.TAPI(r, "method_not_allowed")})
	return false
}

// GET /admin/api/provider-instances
func handleProviderInstances(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	instances, err := providers.SnapshotInstances()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{
		"instances": instances,
	}})
}

// GET /admin/api/credentials
func handleProviderCredentials(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	if !credentials.HasDefault() {
		httpx.WriteAPI(w, http.StatusServiceUnavailable, httpx.Response{Error: "credentials registry is unavailable"})
		return
	}
	snapshot, err := credentials.Default().Snapshot()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{
		"credentials": snapshot,
	}})
}

// Display aliases are added at the API boundary; the offering's stored and
// upstream model identities remain unchanged.
type modelOfferingView struct {
	domain.ModelOffering
	FamilyID           domain.ProviderFamilyID        `json:"familyId,omitempty"`
	FamilyName         string                         `json:"familyName,omitempty"`
	FamilyQualifiedID  string                         `json:"familyQualifiedId,omitempty"`
	QualifiedID        string                         `json:"qualifiedId,omitempty"`
	ProviderName       string                         `json:"providerName,omitempty"`
	CapabilityEvidence domain.ModelCapabilityEvidence `json:"capabilityEvidence"`
}

// GET /admin/api/model-offerings
func handleModelOfferings(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	offerings, err := providers.SnapshotModelOfferings()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	instances, err := providers.SnapshotInstances()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	names := make(map[domain.ProviderInstanceID]string, len(instances))
	byID := make(map[domain.ProviderInstanceID]domain.ProviderInstance, len(instances))
	for _, instance := range instances {
		names[instance.ID] = instance.Name
		byID[instance.ID] = instance
	}
	familyState, err := providers.SnapshotProviderFamilies()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	cfg := config.Live()
	views := make([]modelOfferingView, len(offerings))
	for i, offering := range offerings {
		views[i] = modelOfferingView{
			ModelOffering: offering, ProviderName: names[offering.ProviderID],
			CapabilityEvidence: offering.CapabilityEvidence(),
		}
		if prefix := cfg.ProviderModelPrefix(string(offering.ProviderID)); prefix != "" {
			views[i].QualifiedID = prefix + "/" + offering.ModelID
		}
		instance := byID[offering.ProviderID]
		if family, ok := familyState.Families[instance.FamilyID]; ok && !family.Tombstoned {
			views[i].FamilyID = family.ID
			views[i].FamilyName = family.Name
			views[i].FamilyQualifiedID = family.Prefix + "/" + offering.ModelID
		}
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{
		"offerings": views,
	}})
}

// GET /admin/api/provider-families
func handleProviderFamilies(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	state, err := providers.SnapshotProviderFamilies()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	instances, err := providers.SnapshotInstances()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	offerings, err := providers.SnapshotFamilyOfferings()
	if err != nil {
		httpx.WriteAPI(w, http.StatusInternalServerError, httpx.Response{Error: err.Error()})
		return
	}
	type familyInstance struct {
		ID      domain.ProviderInstanceID `json:"id"`
		Name    string                    `json:"name"`
		Enabled bool                      `json:"enabled"`
	}
	type familyView struct {
		domain.ProviderFamily
		Instances []familyInstance `json:"instances"`
	}
	byID := map[domain.ProviderInstanceID]domain.ProviderInstance{}
	for _, instance := range instances {
		byID[instance.ID] = instance
	}
	views := make([]familyView, 0)
	for _, family := range state.SortedFamilies() {
		view := familyView{ProviderFamily: family, Instances: []familyInstance{}}
		for instanceID, familyID := range state.InstanceFamilies {
			if familyID == family.ID {
				instance := byID[instanceID]
				view.Instances = append(view.Instances, familyInstance{ID: instanceID, Name: instance.Name, Enabled: instance.Enabled})
			}
		}
		sort.Slice(view.Instances, func(i, j int) bool { return view.Instances[i].ID < view.Instances[j].ID })
		views = append(views, view)
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{
		"families": views, "offerings": offerings,
		"migration": state.Migration, "defaultProviderByModel": state.DefaultProviderByModel,
	}})
}

// POST /admin/api/provider-families/default
func handleProviderFamilyDefault(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.WriteAPI(w, http.StatusMethodNotAllowed, httpx.Response{Error: i18n.TAPI(r, "method_not_allowed")})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	defer r.Body.Close()
	var request struct {
		ModelID  string                  `json:"modelId"`
		FamilyID domain.ProviderFamilyID `json:"familyId"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: "invalid_json"})
		return
	}
	if err := providers.SetDefaultProviderFamily(request.ModelID, request.FamilyID); err != nil {
		httpx.WriteAPI(w, http.StatusBadRequest, httpx.Response{Error: err.Error()})
		return
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: request})
}

// GET /admin/api/provider-state
//
// Until is the eligibility cooldown and ResetAt is a known quota reset; both
// are reported separately so a fallback cooldown is never presented as an exact
// upstream reset. Source and Confidence identify the evidence.
func handleProviderState(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	var observations any = []any{}
	if providerstate.HasDefault() {
		observations = providerstate.Default().Snapshot("")
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{
		"observations":        observations,
		"runtimeState":        providers.RuntimeStateHealth(),
		"providerPerformance": providers.SnapshotProviderPerformance(),
	}})
}

// GET /admin/api/egress-profiles
func handleEgressProfiles(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	profiles := []egress.Profile{}
	globalID := ""
	if egress.HasDefault() {
		profiles = egress.Default().Profiles()
		globalID = egress.Default().GlobalID()
	}
	httpx.WriteAPI(w, http.StatusOK, httpx.Response{Success: true, Data: map[string]any{
		"profiles":        profiles,
		"globalProfileId": globalID,
	}})
}
