package combos

import (
	"fmt"
	"log"
	"routenest/internal/domain"
	"routenest/internal/providers"
	"sort"
	"strings"
)

// ApplyLog 把组合运行轨迹写入请求日志（保持 Model 语义为实际服务模型）。
func ApplyLog(reqLog *domain.RequestLog, combo domain.ModelCombo, trace []domain.AttemptLog, servedModel string) {
	reqLog.RequestedModel = combo.ID
	reqLog.ComboID = combo.ID
	reqLog.ComboName = combo.Name
	reqLog.Attempts = trace
	fallback := 0
	for _, a := range trace {
		if a.Outcome == "failed" || a.Outcome == "skipped" {
			fallback++
		}
	}
	reqLog.FallbackCount = fallback
	reqLog.FallbackUsed = fallback > 0
	if servedModel != "" {
		reqLog.Model = servedModel
	}
}

// ApplyTrace 把组合运行结果写入请求日志。
func ApplyTrace(reqLog *domain.RequestLog, combo domain.ModelCombo, run Run) {
	ApplyLog(reqLog, combo, run.Trace, run.Model)
}

// TraceSummary 生成简洁的失败说明（用于最终错误信息）。
func TraceSummary(combo domain.ModelCombo, run Run) string {
	var attempted []string
	for _, a := range run.Trace {
		if a.Outcome == "success" {
			continue
		}
		label := a.Model
		if a.ProviderName != "" {
			label = a.ProviderName + "/" + a.Model
		}
		attempted = append(attempted, fmt.Sprintf("%s(%s)", label, a.Outcome))
	}
	sort.Strings(attempted)
	if len(attempted) == 0 {
		return fmt.Sprintf("model %q unavailable", combo.ID)
	}
	return fmt.Sprintf("model %q unavailable: %s", combo.ID, strings.Join(attempted, ", "))
}

// ============================================================================
// 管理 API
// ============================================================================

// Catalog 返回组合条目可引用的模型目录（供管理页选择器使用）。
func Catalog() []map[string]any {
	offerings, err := providers.SnapshotFamilyOfferings()
	if err != nil {
		log.Printf("combo model catalog: %v", err)
		return nil
	}
	instances, err := providers.SnapshotInstances()
	if err != nil {
		log.Printf("combo provider catalog: %v", err)
		return nil
	}
	byID := make(map[domain.ProviderInstanceID]domain.ProviderInstance, len(instances))
	for _, instance := range instances {
		byID[instance.ID] = instance
	}
	out := make([]map[string]any, 0, len(offerings))
	for _, offering := range offerings {
		if len(offering.Instances) == 0 {
			continue
		}
		instance := byID[offering.Instances[0].ProviderID]
		access := offering.Instances[0].Access
		freeEligible := offering.Instances[0].FreeOnlyEligible()
		for _, child := range offering.Instances[1:] {
			if child.Access != access {
				access = domain.AccessUnknown
			}
			if child.FreeOnlyEligible() != freeEligible {
				freeEligible = false
			}
		}
		cost := "pass"
		if freeEligible {
			cost = "free"
		} else if access == domain.AccessUnknown {
			cost = "unknown"
		}
		source := "provider"
		providerID := string(offering.Instances[0].ProviderID)
		switch offering.FamilyID {
		case "cline":
			source, providerID = "cline", "cline"
		case "opencode":
			source, providerID = "zen", "opencode"
		}
		entry := map[string]any{
			"id": offering.ModelID, "familyId": string(offering.FamilyID), "familyName": offering.FamilyName, "qualifiedId": offering.QualifiedID,
			"providerId": providerID, "instanceCount": offering.InstanceCount, "eligibleInstanceCount": offering.EligibleCount,
			"provider": instance.Name, "providerName": instance.Name, "source": source,
			"cost": cost, "access": access, "accessSummary": offering.AccessSummary, "costSummary": offering.CostSummary,
			"context": offering.Instances[0].Context, "output": offering.Instances[0].Output,
			"disabled": offering.EligibleCount == 0, "delisted": offering.Instances[0].Delisted,
		}
		out = append(out, entry)
	}
	return out
}
