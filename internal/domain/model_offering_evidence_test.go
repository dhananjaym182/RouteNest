package domain

import "testing"

func TestCapabilityEvidenceClassifiesDeclaredManualVerifiedAndUnknown(t *testing.T) {
	declared := ModelOffering{
		Access: AccessFree, TierSignal: "pricing-zero", TierDecidedAt: 1700000001,
		Context: 128000, Output: 8192,
	}
	evidence := declared.CapabilityEvidence()
	if evidence.Access.Evidence != CapabilityEvidenceDeclared || evidence.Access.Value != "free" || evidence.Access.EvidenceAt != 1700000001 {
		t.Fatalf("declared access = %+v", evidence.Access)
	}
	if evidence.ContextLimit.Evidence != CapabilityEvidenceDeclared || evidence.ContextLimit.Limit != 128000 {
		t.Fatalf("declared context = %+v", evidence.ContextLimit)
	}
	if evidence.OutputLimit.Evidence != CapabilityEvidenceDeclared || evidence.OutputLimit.Limit != 8192 {
		t.Fatalf("declared output = %+v", evidence.OutputLimit)
	}
	if evidence.InputModalities.Evidence != CapabilityEvidenceUnknown || evidence.ToolUse.Evidence != CapabilityEvidenceUnknown {
		t.Fatalf("missing metadata should be unknown: %+v", evidence)
	}

	manual := ModelOffering{
		Access: AccessPaidAPI, TierSignal: "manual", TierDecidedAt: 1700000002,
		Context: 64000, Output: 4096, MetaLocked: true,
		ThinkingLevels: []string{"low", "high"}, InputModalities: []string{"text", "image"}, OutputModalities: []string{"text"},
	}
	evidence = manual.CapabilityEvidence()
	if evidence.Access.Evidence != CapabilityEvidenceManual || evidence.Access.EvidenceAt != 1700000002 {
		t.Fatalf("manual access = %+v", evidence.Access)
	}
	if evidence.ContextLimit.Evidence != CapabilityEvidenceManual || evidence.OutputLimit.Evidence != CapabilityEvidenceManual {
		t.Fatalf("manual limits = context %+v output %+v", evidence.ContextLimit, evidence.OutputLimit)
	}
	if evidence.ThinkingLevels.Evidence != CapabilityEvidenceManual || len(evidence.ThinkingLevels.Values) != 2 {
		t.Fatalf("manual thinking = %+v", evidence.ThinkingLevels)
	}
	if evidence.InputModalities.Evidence != CapabilityEvidenceManual || evidence.OutputModalities.Evidence != CapabilityEvidenceManual {
		t.Fatalf("manual modalities = input %+v output %+v", evidence.InputModalities, evidence.OutputModalities)
	}

	verified := ModelOffering{Access: AccessFreeTier, AllowanceVerified: true, TierSignal: "allowlist", TierDecidedAt: 1700000003}
	evidence = verified.CapabilityEvidence()
	if evidence.Access.Evidence != CapabilityEvidenceVerified || evidence.Access.EvidenceAt != 1700000003 {
		t.Fatalf("verified access = %+v", evidence.Access)
	}

	unknown := ModelOffering{Access: AccessUnknown}.CapabilityEvidence()
	if unknown.Access.Evidence != CapabilityEvidenceUnknown || unknown.ContextLimit.Evidence != CapabilityEvidenceUnknown ||
		unknown.OutputLimit.Evidence != CapabilityEvidenceUnknown || unknown.ToolUse.Evidence != CapabilityEvidenceUnknown {
		t.Fatalf("unknown evidence = %+v", unknown)
	}
}

func TestCapabilityEvidenceDoesNotChangeFreeOnlyOrDelistedState(t *testing.T) {
	offering := ModelOffering{
		ProviderID: "p", ModelID: "m", Delisted: true,
		Access: AccessFreeTier, AllowanceVerified: true, TierSignal: "allowlist",
		ProviderPolicy: AccessPolicyDetect,
	}
	before := offering.FreeOnlyDecision()
	evidence := offering.CapabilityEvidence()
	after := offering.FreeOnlyDecision()
	if before != after {
		t.Fatalf("capability evidence changed free-only decision: %+v -> %+v", before, after)
	}
	if !before.Eligible || before.Basis != BasisClass {
		t.Fatalf("verified free-tier decision = %+v", before)
	}
	if evidence.Access.Evidence != CapabilityEvidenceVerified {
		t.Fatalf("delisted verified access = %+v", evidence.Access)
	}
	if !offering.Delisted || offering.ProviderID != "p" || offering.ModelID != "m" {
		t.Fatalf("capability evidence mutated offering: %+v", offering)
	}
}

func TestCapabilityEvidenceOmitsMissingTimestamps(t *testing.T) {
	offering := ModelOffering{Access: AccessFree, TierSignal: "manual"}
	evidence := offering.CapabilityEvidence()
	if evidence.Access.Evidence != CapabilityEvidenceManual || evidence.Access.EvidenceAt != 0 {
		t.Fatalf("manual access without timestamp = %+v", evidence.Access)
	}
	if evidence.ContextLimit.EvidenceAt != 0 || evidence.InputModalities.EvidenceAt != 0 {
		t.Fatalf("evidence invented a timestamp: %+v", evidence)
	}
}
