package admin_test

import (
	"net/http"
	"strings"
	"testing"

	"routenest/internal/admin"
	"routenest/internal/providers"
	"routenest/internal/routing"
)

func TestModelConnectivityOpenCodeWithoutDefaultFamily(t *testing.T) {
	f := newNamespaceProbeFixture(t)
	const model = "connectivity-only-zen"
	installPool(t, []Model{{ID: model, Source: "zen", Cost: "free", Status: "active", TierSignal: "manual"}})
	state, err := providers.SnapshotProviderFamilies()
	if err != nil || state.DefaultProviderByModel[model] != "" {
		t.Fatal("fixture must have no default family")
	}
	checkpoint := f.checkpoint()
	code, response := postAdminJSON(t, admin.HandleAdminModelTest, `{"model":"`+model+`","providerId":"opencode"}`)
	result := dataMap(t, response)
	if code != http.StatusOK || result["ok"] != true || result["upstream"] != "opencode" {
		t.Fatalf("independent OpenCode connectivity was blocked: %+v", result)
	}
	calls := f.callsAfter(checkpoint)
	if len(calls) != 1 || calls[0].provider != "opencode" || calls[0].model != model {
		t.Fatalf("probe changed provider/model identity: %+v", calls)
	}
	if _, _, err := routing.ResolveModelReference(model); err == nil || !strings.Contains(err.Error(), "no configured default provider family") {
		t.Fatalf("production bare-ID routing must still require a default: %v", err)
	}
}

func TestModelConnectivityExplicitInstanceDoesNotUseDefaultSibling(t *testing.T) {
	f := newNamespaceProbeFixture(t)
	checkpoint := f.checkpoint()
	_, response := postAdminJSON(t, admin.HandleAdminModelTest, `{"model":"`+namespaceProbeRawModel+`","providerId":"`+f.sibling.ID+`"}`)
	result := dataMap(t, response)
	if result["ok"] != true || result["providerId"] != f.sibling.ID {
		t.Fatalf("explicit probe target was ignored: %+v", result)
	}
	f.requireCall(t, checkpoint, "sibling")
}

func TestModelConnectivityUnknownTargetNeverFallsBack(t *testing.T) {
	f := newNamespaceProbeFixture(t)
	checkpoint := f.checkpoint()
	_, response := postAdminJSON(t, admin.HandleAdminModelTest, `{"model":"`+namespaceProbeRawModel+`","providerId":"missing-instance"}`)
	if dataMap(t, response)["ok"] != false || len(f.callsAfter(checkpoint)) != 0 {
		t.Fatal("unknown connectivity target fell through to a sibling")
	}
}

func TestModelConnectivityAmbiguousRawIDRequiresInstance(t *testing.T) {
	f := newNamespaceProbeFixture(t)
	checkpoint := f.checkpoint()
	_, response := postAdminJSON(t, admin.HandleAdminModelTest, `{"model":"`+namespaceProbeRawModel+`"}`)
	if dataMap(t, response)["ok"] != false || len(f.callsAfter(checkpoint)) != 0 {
		t.Fatal("ambiguous independent probe silently selected an offering")
	}
}

func TestModelConnectivityConflictAndMissingModelStayInsideTarget(t *testing.T) {
	f := newNamespaceProbeFixture(t)
	checkpoint := f.checkpoint()
	for _, request := range []string{
		`{"model":"cl/` + namespaceProbeRawModel + `","providerId":"` + f.sibling.ID + `"}`,
		`{"model":"op/` + namespaceProbeRawModel + `","providerId":"` + f.sibling.ID + `"}`,
		`{"model":"as/` + namespaceProbeRawModel + `","providerId":"` + f.sibling.ID + `"}`,
		`{"model":"` + namespaceProbeRawModel + `","providerId":""}`,
	} {
		_, response := postAdminJSON(t, admin.HandleAdminModelTest, request)
		if dataMap(t, response)["ok"] != false {
			t.Fatalf("invalid target/qualification succeeded: %s", request)
		}
	}
	if len(f.callsAfter(checkpoint)) != 0 {
		t.Fatal("conflicting connectivity target reached an upstream")
	}
	_, response := postAdminJSON(t, admin.HandleAdminModelTest, `{"model":"as/`+namespaceProbeRawModel+`","providerId":"`+f.providerID+`"}`)
	if dataMap(t, response)["ok"] != true {
		t.Fatalf("matching qualified probe failed: %+v", response)
	}
	f.requireCall(t, checkpoint, "antseed")
}

func TestNativeClineCredentialDeletionProtected(t *testing.T) {
	installConfig(t, admin.DefaultProxyConfig())
	installPool(t, nil, comboTestAccount("protected-native"))
	for _, path := range []string{"/admin/api/accounts/delete", "/admin/api/accounts/delete-all"} {
		code, response := postAdminRoute(t, path, `{"accountId":"protected-native"}`)
		if code != http.StatusForbidden || response.Success {
			t.Errorf("native credential deletion must be rejected: path=%s code=%d", path, code)
		}
	}
}
