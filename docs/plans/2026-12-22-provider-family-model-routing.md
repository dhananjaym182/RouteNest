# Provider-Family Model Routing Implementation Plan

> **For implementation:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Do not start implementation until this plan has been reviewed as a whole.

**Goal:** Give every provider family an immutable identity and stable model namespace, keep same-family instances/accounts pooled beneath it, and make both qualified and unqualified model requests route through exactly one family unless an explicitly ordered Routing Combo selects another family.

**Architecture:** Add a versioned, atomic provider-family state store that owns family records, instance-to-family membership, canonical family prefixes, per-raw-model default-family selections, and migration status. Preserve provider-instance offering and account/credential state as the routing truth; expose family/model as the selectable client identity and keep per-instance upstream mapping, access, pricing, capabilities, quota, cooldown, and eligibility on each candidate. Qualified aliases pin a family; raw IDs resolve through one configured default family; only explicit combo entries can move between families. Migrate old namespaces, aliases, chains, combos, and the free route through a dry-run/review/apply flow, preserving exact legacy instance pins and reporting ambiguous decisions.

**Tech Stack:** Go 1.26, existing RouteNest stores and HTTP admin API, embedded vanilla JavaScript/HTML/CSS, Node built-in test runner, existing controlled-upstream integration tests.

**Approved design:** `docs/plans/2026-12-22-provider-family-model-isolation-design.md` (commit `4cd5593`, amended in this planning pass for immutable family IDs and strict raw-ID defaults).

---

## Non-negotiable invariants

1. A `ProviderFamilyID`, a configured `ProviderInstanceID`, and an account/credential ID are distinct values with distinct lifecycle and state.
2. Built-in family IDs are stable provider definition IDs (with fixed Cline and OpenCode Zen identities). A new custom integration gets a new immutable family ID by default. Joining another custom family requires an explicit family selection; names, endpoints, and shared model IDs never implicitly merge custom families.
3. `ProviderFamilyOffering` is keyed by `(ProviderFamilyID, raw ModelID)`. Different families with the same raw ID stay distinct in admin catalog, public qualified IDs, combos, and routing.
4. Existing `ModelOffering` route state remains keyed by `(ProviderInstanceID, raw ModelID)`. `UpstreamModelID`, access/pricing evidence, capabilities, availability, cooldowns, budgets, egress, and credential eligibility are retained per instance/account and are never borrowed across providers.
5. `family-prefix/raw-model-id` is strict. If no eligible instance/account exists in that family, fail without crossing to another family.
6. A bare raw model ID resolves through exactly one `DefaultProviderByModel[rawModelID]`. If no default is configured or that family no longer offers the model, fail clearly. Do not fall through to another family.
7. Cross-family fallback occurs only through explicitly ordered, family-pinned Routing Combo entries. Global fallback chains may retry models only within the original family. The legacy `free` route must become a visible/reviewable ordered combo route, not a hidden family-switch loop.
8. Preserve existing alias names and rewrite precedence, exact saved instance pins, combo IDs/order/settings, upstream raw IDs, and API routes wherever their old target is unambiguous. Report ambiguous targets; do not silently pick a provider.
9. Family state writes are atomic and versioned. A crash between provider-store and family-store writes is recoverable and idempotent. No partially migrated mapping is advertised as successful.
10. No credentials, tokens, raw API keys, or unredacted connection details enter family/catalog projections, browser storage, or logs.

## Planned data structures and persistence

### New domain types

Create `internal/domain/provider_family.go` with:

- `ProviderFamilyID` as a validated stable string type.
- `ProviderFamily` with immutable ID, optional stable built-in `DefinitionID`, display label, canonical client model prefix, created/updated timestamps, and tombstone/reserved status. Display label may change; ID/prefix may not be reassigned.
- `ProviderFamilyState` (versioned JSON owner) with `Families`, `InstanceFamilies`, `FamilyPrefixes`, `DefaultProviderByModel`, migration version/status/report, and an optional pending-operation journal record.
- `ProviderFamilyOffering` with family ID/name/prefix, raw model ID, qualified client ID, and child provider-instance offerings. Aggregate counts and summaries are labeled as summaries; all authoritative access/cost/capability and availability facts stay on child instance offering rows.
- Explicit family identity fields on routing candidates/snapshots, without replacing instance ID or credential ID.

Keep `domain.ModelOffering` identity unchanged. Extend `domain.ProviderInstance` with a family ID projection. Extend `domain.ComboEntry` additively with `providerFamilyId,omitempty`; retain old `Source` and `Provider` values for existing exact Cline/Zen/custom-instance pins.

### New provider-family state file

Add `internal/store/providerfamilies/store.go` and focused tests. Persist `.routenest-provider-families.json` atomically under the normal secure data directory. The file owns:

- immutable family records and reserved aliases, including tombstones;
- `instanceID -> familyID` membership;
- `prefix -> familyID` canonical namespace reservation;
- `rawModelID -> familyID` unqualified default routing;
- schema version and migration journal/report.

The existing `.routenest-config.json` `ProviderModelPrefixes` map remains the compatibility map for exact legacy instance namespaces. Do not remap an old instance prefix to a family. Existing model aliases and combos remain in the existing config store and are migrated through the existing config owner.

Add a family-state owner in `internal/providers/family_state.go` (or the repository's established provider owner package after confirming conventions). It must provide deterministic, deep-copy snapshots and validated mutations. New writes use an explicit staged operation: write a pending family-state journal, save the provider/config change through the owning package, finalize the family-state journal, and replay/repair incomplete operations on startup. Never hold family-state locks while calling provider/config stores; snapshot first and document lock ordering.

## Task 1: Family-state domain and atomic store

**Files:**
- Create: `internal/domain/provider_family.go`
- Create: `internal/store/providerfamilies/store.go`
- Create: `internal/store/providerfamilies/store_test.go`
- Modify: `internal/domain/provider.go`
- Modify: `internal/domain/model_offering.go`
- Modify: `internal/domain/combo.go`

**Step 1: Add failing domain/store tests.** Cover valid/invalid family IDs, deep-copy ownership, deterministic ordering, schema version compatibility, atomic save/load, malformed file behavior, default mapping validation, prefix uniqueness, tombstone reservation, duplicate instance membership, and refusal to reassign an immutable family prefix.

**Step 2: Verify red.** Run `go test ./internal/store/providerfamilies ./internal/domain`; new tests must fail on missing types/behavior.

**Step 3: Add the smallest domain structs and store API.** Use existing `internal/store/*` atomic-write patterns and `platform.ResolveDataPath`; do not add provider-specific policy to the store package.

**Step 4: Verify green and race safety.** Run `go test -race ./internal/store/providerfamilies ./internal/domain`.

**Step 5: Commit.** `feat(domain): add provider family identity and state store`.

## Task 2: Immutable family registry, instance membership, and provider save lifecycle

**Files:**
- Create: `internal/providers/family_state.go`
- Create: `internal/providers/family_state_test.go`
- Modify: `internal/providers/admin_service.go`
- Modify: `internal/providers/instances.go`
- Modify: `internal/providers/registry.go`
- Modify: `internal/providers/model_prefixes.go`
- Modify: `internal/app/runtime_state_compat.go`
- Modify: relevant provider store/model fixtures

**Step 1: Test built-in and custom identity boundaries.** Assert that built-in `DefinitionID` maps to one immutable family; two separate custom saves with the same normalized name remain separate families by default; explicitly selecting an existing family joins it; display-name edits do not change family ID/prefix; different endpoints do not merge; deleting the last instance tombstones but does not free a family ID/prefix.

**Step 2: Test provider-save crash recovery.** Inject failures after journal write, provider save, and family-state finalize. Restart/replay must converge to either the prior state or the requested complete state, not a silently remapped family. Ensure failed operations do not expose an invalid family route.

**Step 3: Implement family membership and lifecycle API.** Generate custom family IDs from cryptographic randomness (not timestamps); resolve built-ins by stable definition ID; accept an explicit `familyId` only if it exists and is assignable. A new custom provider gets a unique family unless `familyId` is supplied. Provider rename changes display label under an explicit family-name policy but not ID or prefix.

**Step 4: Extend provider instance projections.** `SnapshotInstances` joins the family owner and returns stable `familyId` plus canonical family prefix without secrets. Missing membership is a startup-repair condition, not an invented name-based merge.

**Step 5: Test, format, and commit.** Run `go test -race ./internal/providers ./internal/store/providerfamilies ./internal/app`; commit `feat(providers): persist immutable provider family membership`.

## Task 3: Legacy migration preview, journal, and safe apply API

**Files:**
- Create: `internal/providers/family_migration.go`
- Create: `internal/providers/family_migration_test.go`
- Create: `internal/admin/provider_family_api.go`
- Create: `internal/admin/provider_family_api_test.go`
- Modify: `internal/admin/routes.go`
- Modify: `internal/app/runtime_state_compat.go`
- Modify: config/provider migration tests as needed

**Step 1: Define a dry-run migration result test.** Given legacy instances, saved prefixes, model offerings, aliases, global chain, free chain, and combos, assert deterministic family IDs/membership proposals, default-model proposals, exact legacy pin preservation, migration warnings, and `needsDecision` entries for ambiguous raw defaults or dynamic combo ordering. Dry-run must not mutate any store.

**Step 2: Define apply/idempotence/failure tests.** Apply a fully reviewed migration, restart, rerun, and assert no changes. Inject each store save failure; the journal must report `pending/failed`, never `complete`, and retry must converge.

**Step 3: Implement migration rules.** Map native Cline/OpenCode and known provider records by immutable definition IDs. Assign every unknown legacy custom provider instance its own generated family by default—never group solely by matching name. Only explicit operator grouping joins custom families. Infer a raw-ID default automatically only when one family offers that ID or an existing persisted explicit preference uniquely identifies one; otherwise mark it unresolved and show family/instance/account facts.

**Step 4: Preserve legacy references.** Keep every `ProviderModelPrefixes` binding pointed to its old instance ID. Parse old `model@provider`, alias provider fields, `opencode/model`, and combo `source/provider` pins using the pre-migration rules, then produce an exact-target migration record. Do not turn an old instance pin into a family pin.

**Step 5: Add authenticated endpoints.** Add `GET /admin/api/provider-families/migration` for a read-only preview and `POST /admin/api/provider-families/migration/apply` for a reviewed payload containing explicit custom-family joins, raw-model defaults, and combo ambiguity decisions. Validate all IDs and targets server-side; return applied, skipped, ambiguous, and failed items. Reuse existing admin permission gates and redaction conventions.

**Step 6: Verify API contracts and commit.** Run `go test ./internal/providers ./internal/admin ./internal/config`; commit `feat(admin): add reviewable provider family migration`.

## Task 4: Family-level offering projection and discovery propagation

**Files:**
- Create: `internal/providers/family_offerings.go`
- Create: `internal/providers/family_offerings_test.go`
- Modify: `internal/providers/offering_projection.go`
- Modify: `internal/models/offerings.go` only if a projection helper is reusable without merging state
- Modify: `internal/providers/model_import.go`
- Modify: `internal/providers/model_sync.go`
- Modify: `internal/providers/model_projection.go`
- Modify: `internal/domain/provider_family.go`

**Step 1: Add failing projection tests.** Cover same raw ID in Zen/OpenRouter; same raw ID across two custom families; two instances in one family; multiple connections in an instance; different model maps; different access/cost/capability metadata; per-instance disabled/delisted/cooldown state; and partial credential availability. Assert one family/model selection identity per family but distinct child instance routes.

**Step 2: Verify red.** Run `go test ./internal/providers -run 'TestProviderFamilyOffering'`.

**Step 3: Build family projections from `SnapshotModelOfferings`.** Preserve each existing instance `ModelOffering`; derive the family offering as an index only. Never use the first same-ID `domain.Model` row as metadata for another provider. Report family summaries as `varies` when child instances disagree.

**Step 4: Propagate family identity through discovery/import/sync.** Discovery and import batches continue to carry raw upstream IDs. Family ownership is resolved from the saved provider instance; no family prefix is written into `ModelIDs`, `ModelMap`, or upstream HTTP. Newly discovered/approved models appear under the instance's family and keep their metadata scoped to that instance.

**Step 5: Run tests and commit.** Run `go test -race ./internal/providers ./internal/models ./internal/modelcatalog`; commit `feat(models): project family offerings without merging instance state`.

## Task 5: Canonical family aliases and public/admin model catalog APIs

**Files:**
- Modify: `internal/config/provider_model_prefixes.go` (legacy instance parser only; do not remap)
- Modify: `internal/routing/model_offerings.go`
- Modify: `internal/routing/catalog.go`
- Modify: `internal/admin/provider_system_api.go`
- Modify: `internal/combos/combos_projections.go`
- Create/modify: routing and admin namespace tests

**Step 1: Test namespace precedence.** Verify family aliases `op/model`, `or/model`, and generated custom-family prefixes map to family IDs; old instance prefixes still map to exact instance IDs; raw upstream IDs containing `/` or `@` remain intact unless the first segment is a registered family or legacy prefix; collisions fail closed.

**Step 2: Add family projection fields without breaking old fields.** `/admin/api/model-offerings` keeps current instance rows and adds `familyId`, `familyName`, family-qualified ID, and account/instance availability summaries. `/admin/api/provider-families` returns redacted family and membership projections. Combo catalog rows add `familyId`, qualified ID, availability, and preserve existing `providerId`, `source`, and raw `id` fields for legacy clients.

**Step 3: Advertise qualified aliases and strict raw defaults.** `/v1/models` advertises one `familyPrefix/rawID` per enabled family offering and one bare raw ID only when a valid default family exists. Preserve alias listing precedence and prevent a raw upstream slash from being misclassified. Validate default family membership before advertisement.

**Step 4: Test all API projections.** Assert no same-ID family collapse, no leaked credentials, and consistent prefix identity between `/v1/models`, provider instances, offerings, and combo catalog. Run `go test ./internal/admin ./internal/routing ./internal/combos ./internal/integration -run 'Test.*(Family|Namespace|Catalog)'`.

**Step 5: Commit.** `feat(catalog): expose provider family model identities`.

## Task 6: Raw-model defaults and alias resolution

**Files:**
- Modify: `internal/routing/model_reference.go`
- Modify: `internal/routing/model_policy.go`
- Modify: `internal/routing/entitlement_policy.go`
- Modify: `internal/routing/snapshot.go`
- Modify: config snapshot/clone/validation files if default mapping is exposed in `ProxyConfig`
- Modify: `internal/adminapi/config.go` only if existing config API is selected for default-map read/write
- Test: routing alias/default/namespace unit tests

**Step 1: Test default resolver behavior first.** A qualified family alias pins exactly that family; a bare ID resolves to `DefaultProviderByModel`; missing, missing-offering, disabled-family, conflicting, and stale defaults return deterministic errors. A model with two families cannot infer one from iteration order. Existing alias names with explicit instance pins remain exact.

**Step 2: Define one canonical `ResolvedModelReference`.** Add explicit `FamilyID`, optional legacy exact `ProviderID`, and raw `ModelID` fields (or an equivalent typed structure) so instance and family pins cannot be conflated. Preserve current parse precedence: administrator alias application, registered family prefix, legacy exact instance namespace, then raw ID/default lookup. Retain literal nested slash and `@` model IDs.

**Step 3: Apply strict default resolution consistently.** Route all unqualified request entry points, alias targets, free-chain items, preview inputs, and model capability lookups through the same default map. Do not let `ResolveClientModel`, `ResolveModelReference`, and planner snapshot capture disagree.

**Step 4: Verify alias rewrite compatibility.** Characterize old non-forced/forced alias behavior and alias-to-alias/combo cases. Preserve alias names and rewrite precedence; provider-selected aliases resolve to a strict family or exact legacy instance target. Add migration errors for aliases whose target family is unresolved.

**Step 5: Run focused tests and commit.** Run `go test ./internal/routing ./internal/config ./internal/adminapi`; commit `feat(routing): resolve raw ids through explicit family defaults`.

## Task 7: Family-aware candidate planner and all direct dispatch paths

**Files:**
- Modify: `internal/routing/candidates.go`
- Modify: `internal/routing/snapshot.go`
- Modify: `internal/routing/preview.go`
- Modify: `internal/routing/dispatch.go`
- Modify: `internal/app/dispatch_compat.go`
- Modify: `internal/providers/selection.go`
- Modify: `internal/providers/client.go`
- Modify: `internal/proxycore/unified_dispatch.go`
- Add/modify: `internal/routing/*family*test.go`, `internal/integration/*family*test.go`

**Step 1: Add planner tests with controlled family instances.** Given a family with two provider instances, one unavailable and one available, select only eligible same-family routes; given a sibling family with a cheaper/free model, it must not appear in candidates. Assert candidate contains family ID, instance ID, credential/account ID, offering metadata, and upstream model ID.

**Step 2: Implement family filtering.** Extend `CandidatePin` or introduce a typed provider-family pin. `planForModel` filters offerings by `instanceFamilies[ProviderID]` when family-pinned, and still applies per-instance provider priority, weight, strategy, access policy, budget, cooldown, connection status, and egress. Exact old instance pins continue to filter by instance ID.

**Step 3: Route to each candidate's upstream model map.** Family routing must not pass the family-qualified name upstream. Use the candidate instance's `UpstreamModelID` and that instance's adapter/protocol. Preserve account/connection rotation within the selected instance and configured family ordering among instances.

**Step 4: Wire ingress and preview.** Apply the same resolved family/default to OpenAI Chat Completions, Responses, Anthropic Messages, and Gemini ingress, non-streaming and streaming. Route previews show family, selected instance, account/credential status, upstream model, exclusions, and no cross-family candidates. Logs retain requested alias and actual provider instance.

**Step 5: Test and commit.** Run `go test -race ./internal/routing ./internal/providers ./internal/proxycore ./internal/integration -run 'Test.*(Family|Namespace|ProviderPin|Responses|Anthropic|Gemini)'`; commit `feat(routing): pin model candidates to provider families`.

## Task 8: Remove implicit cross-family fallback

**Files:**
- Modify: `internal/routing/dispatch.go`
- Modify: `internal/routing/failover.go`
- Modify: `internal/routing/dispatch_scope.go`
- Modify: `internal/routing/catalog.go`
- Modify: `internal/routing/account_health.go`
- Modify: `internal/proxycore/unified_dispatch.go`
- Modify: `internal/app/dispatch_compat.go`
- Modify: `internal/zen/zen_health.go` only where the existing auto failover state controls routing
- Modify: `internal/egress/retry_policy.go` only if model cap semantics are no longer applicable

**Step 1: Characterize every current cross-family path.** Add controlled-upstream tests proving current behavior for: raw provider→Cline fallback, raw Cline→custom provider attempt, model-chain family changes, `free` expansion, Zen→Cline, Cline→Zen, scope-based replacement, and combo emergency fallback.

**Step 2: Make ordinary request failover family-local.** Restrict model-chain candidates to the original resolved family. Keep same-family instance/account rotation and retries. Remove automatic provider-to-Cline, Cline-to-provider, and Zen↔Cline transitions from ordinary model requests. Do not affect an explicit combo's ordered attempts.

**Step 3: Give raw `free` an explicit route representation.** Replace hidden cross-family expansion with a managed ordered free-model combo (implementation may use an internal/system combo projection, but it must be visible and editable in the Combos UI). Keep `free` as a compatibility request ID resolving to that combo. Preserve it only when its migration has an explicit reviewed order; otherwise reject/fail closed with a migration guidance error.

**Step 4: Constrain emergency fallback.** Change combo emergency fallback from direct `CallFreeClineAPI` to an explicitly configured ordered fallback combo. Keep the feature opt-in; require the target combo to exist and validate all family-pinned entries. No implicit system-chain execution behind the checkbox.

**Step 5: Cover policy/error boundaries.** Ensure HTTP status, retryability, requested model logging, and user-facing errors remain meaningful when the default family has no route. A family failure must not trigger another family from another layer (context-scope fallback, retry wrapper, streaming retry, or fallback chain).

**Step 6: Run existing and new dispatch tests and commit.** Run `go test -race ./internal/routing ./internal/zen ./internal/proxycore ./internal/app ./internal/integration`; commit `fix(routing): prevent implicit cross-family fallback`.

## Task 9: Family-aware combo schema, validation, execution, and preview

**Files:**
- Modify: `internal/domain/combo.go`
- Modify: `internal/routing/model_reference.go`
- Modify: `internal/combos/combos_validation.go`
- Modify: `internal/combos/combos_store.go`
- Modify: `internal/combos/combos_projections.go`
- Modify: `internal/combos/combos_execution.go`
- Modify: `internal/routing/snapshot.go`
- Modify: `internal/routing/preview.go`
- Modify: combo and integration tests

**Step 1: Add combo identity tests.** Same raw model under two family IDs is not a duplicate; same model/family is one offering regardless of accounts/instances; existing exact `source/provider` entries stay instance-pinned; stale family pins remain pinned and fail closed rather than falling through.

**Step 2: Add `providerFamilyId` support.** Normalize and validate it against a registered family and a declared instance offering. Make `ComboEntryModelReference` emit the canonical family alias. Preserve old JSON and omit the new field for legacy entries when reading.

**Step 3: Execute ordered family candidates.** `CallSingleModel` passes a family pin to the shared planner; one combo entry may rotate through instances/accounts only in that family. On retryable family failure, the combo proceeds to its next entry; that is the only place a different family is attempted. Deterministic request errors retain existing non-retry semantics unless current combo policy says otherwise.

**Step 4: Make combo catalog and validation truthful.** Return raw ID, family ID, qualified ID, instance count, eligible account count, and child availability summary. Validation checks family membership and per-instance offerings, not the ambiguous legacy pool row. Cross-family fallback is represented by two ordered entries.

**Step 5: Add end-to-end tests and commit.** Test Chat, Responses, Anthropic, and Gemini with a first family returning 503 and second family succeeding only inside a combo, and first family failing without any second-family call outside a combo. Commit `feat(combos): route explicit provider family entries`.

## Task 10: Alias, default-family, and saved-combo migration implementation

**Files:**
- Modify: `internal/providers/family_migration.go`
- Modify: `internal/config/policy.go` and relevant alias normalization if required
- Modify: `internal/combos/combos_store.go`
- Modify: `internal/routing/model_reference.go`
- Modify: `internal/admin/provider_family_api.go`
- Add: migration fixtures under `internal/providers/testdata/` or `internal/admin/testdata/`

**Step 1: Add golden migration cases.** Include: single-family raw model; same raw ID in two known families; same raw ID in two custom instances with same display name; explicit legacy instance prefix; `model@provider`; explicit alias provider; alias without provider; global fallback chain crossing families; combo with old exact pin; combo raw entry with deterministic ordering; random/strategy-dependent combo entry; `free` chain; deleted/disabled family reservations; and literal `@`/nested slash IDs.

**Step 2: Implement conservative transformations.** Auto-select a raw default only for a single family or a uniquely persisted preference. Keep legacy aliases' name, force semantics, and exact provider pins. Restrict global chains to same-family models and create an ordered combo migration draft for cross-family chains. Expand old combo raw entries using deterministic old provider order only if demonstrably reproducible; otherwise mark manual review. Convert free/emergency behavior to explicit combo entries while retaining combo ID, name, enabled state, entry order, and emergency intent where representable.

**Step 3: Ensure unresolved state blocks ambiguity only.** A model with no chosen default is not advertised under a bare ID and rejects bare requests with a stable actionable error. Its family-qualified IDs remain available. Do not break unrelated models or require a global all-or-nothing admin migration just to call an unambiguous offering.

**Step 4: Apply with journal and report.** Store stable report IDs and per-item status (`applied`, `needs_decision`, `skipped`, `failed`). Re-running preview/apply must be idempotent. Include candidate family IDs/qualified IDs and safe account counts, but no secret values.

**Step 5: Run golden tests and commit.** `go test -race ./internal/providers ./internal/routing ./internal/combos ./internal/admin`; commit `feat(migration): preserve aliases and combos under strict family routing`.

## Task 11: Admin API contracts for family management and route defaults

**Files:**
- Modify: `internal/admin/provider_family_api.go`
- Modify: `internal/admin/provider_system_api.go`
- Modify: `internal/admin/providers_api.go`
- Modify: `internal/admin/combo_handlers.go` or current combo catalog handler
- Modify: `internal/admin/routes.go`
- Modify: admin route goldens, permission tests, and OpenAPI/docs if maintained

**Step 1: Write endpoint contract tests.** Cover method checks, authenticated read/write permissions, validation, deterministic ordering, stale family IDs, disabled offerings, explicit family joins, prefix reservation, default selection, redaction, and backwards-compatible response fields.

**Step 2: Implement/confirm these API shapes.**

| Endpoint | Contract |
| --- | --- |
| `GET /admin/api/provider-families` | Family IDs/labels/prefixes, member instance IDs/names, counts, and model family offering summaries; secrets omitted. |
| `GET /admin/api/model-offerings` | Existing per-instance offering rows unchanged plus family identity, qualified family ID, and availability summary. |
| `POST /admin/api/providers/save` | Optional `familyId`; absent on create creates a new family, explicit existing ID joins it, existing provider keeps its immutable ID unless reviewed reassignment is requested. Response includes `familyId` and canonical prefix. |
| `POST /admin/api/provider-families/default` | `{modelId, familyId}`; validates a current offering and atomically updates one raw-model default. |
| `GET /admin/api/provider-families/migration` | Read-only dry-run report; does not write or guess ambiguous defaults. |
| `POST /admin/api/provider-families/migration/apply` | Applies reviewed family groupings/defaults/combo decisions through journaled owner operations. |
| `GET /admin/api/combos/catalog` | Keeps legacy fields and adds `familyId`, `qualifiedId`, instance/account counts and eligibility summaries. |

If route registration conventions require alternate paths, use the existing route prefixes but keep one documented canonical route per operation and update route inventory/goldens.

**Step 3: Verify API tests and commit.** Run `go test ./internal/admin ./internal/adminapi ./internal/combos`; commit `feat(admin-api): expose provider family and default routes`.

## Task 12: Provider Connect/setup UI and family selection

**Files:**
- Modify: `internal/admin/ui/html/dialogs/provider_editor.html`
- Modify: `internal/admin/ui/html/dialogs/provider_setup.html`
- Modify: `internal/admin/ui/js/19_provider_setup.js`
- Modify: `internal/admin/ui/js/08_providers_detect.js`
- Modify: `internal/admin/ui/js/18_provider_table.js`
- Modify: `internal/admin/ui/js/07_providers_detail.js`
- Modify: `internal/admin/ui/css/42_pages_providers_import.css`, `44_pages_provider_detail.css`, and/or a new numbered provider-family CSS file registered in `internal/admin/ui_manifest.go`
- Test: `tools/admin_provider_setup_verify.mjs`, provider setup/provider table Node tests

**Step 1: Add UI contract tests.** New custom provider defaults to “New provider family”; family chooser explicitly offers join-existing; built-in preset locks/shows its definition family; account login/pooling remains separate from family grouping; generated prefix previews before save; edit cannot change family accidentally; secrets remain absent.

**Step 2: Implement progressive family selection.** Add a labelled family section to Connect Provider. Show immutable family ID and prefix; require confirmation for joining an existing family; do not use exact normalized names as implicit join behavior. Show same-family instance/account counts and link to the member instances.

**Step 3: Group provider inventory by family.** Retain per-instance cards, endpoint, auth mode, connection pool, enable/disable, test, and model membership. Add family group headers with stable ID, alias, counts, and clear instance-level actions. Preserve existing OAuth login/import, discovery, reviewed approval, and explicit-save flow.

**Step 4: Add accessible/responsive styles.** Use current tokens and component patterns, not a parallel system. Verify keyboard focus, labels, empty/loading/error states, dark/light themes, narrow layout, and translation keys.

**Step 5: Run tests and commit.** Run `node --test tools/admin_provider_table.test.mjs tools/admin_provider_model_rows.test.mjs tools/admin_provider_consistency.test.mjs`, run `node tools/admin_provider_setup_verify.mjs` when its browser prerequisites are available, and run the admin browser verification; commit `feat(ui): make provider family selection explicit`.

## Task 13: Provider-family Model Catalog redesign

**Files:**
- Modify: `internal/admin/ui/html/pages/models.html`
- Modify: `internal/admin/ui/js/13_models.js`
- Modify: `internal/admin/ui/js/13_model_provider_actions.js`
- Modify: `internal/admin/ui/js/13_model_cleanup.js`
- Modify: `internal/admin/ui/js/18_global.js`
- Modify: `internal/admin/ui/css/40_pages_models.css`, `95_control_plane.css`, and relevant CSS layer
- Test: `tools/admin_models_page.test.mjs`, `tools/admin_model_provider_actions.test.mjs`, `tools/admin_provider_model_rows.test.mjs`

**Step 1: Write failing catalog tests.** Same raw ID from Zen/OpenRouter renders two primary family rows; same family across instances renders one primary row and instance detail; family-specific cost/capability values differ; search by raw or qualified ID works; default-family selection only affects bare ID routing and does not change family offering identity.

**Step 2: Replace raw-ID primary merge with family offering grouping.** Keep each qualified family identity independently addressable and expose raw ID as secondary technical data. Expand rows to exact provider instances and account status/counts. Do not place cost or capability edits on an ambiguous shared raw row; label edit scope.

**Step 3: Add default-family control.** For each raw model with multiple family offerings, expose an explicit default selector, show “used by unqualified model IDs,” and call the validated endpoint. For exactly one offering, show the inferred/unique default and allow explicit review. Display unresolved migration warnings with links to the migration panel.

**Step 4: Preserve useful actions.** Provider-specific test, disable, delete, metadata, and offering availability actions pass `(familyId, providerId, rawModelId)` as needed. Existing scoped removal protections remain authoritative. Existing “view offerings” links focus the appropriate family group, not an ambiguous raw model only.

**Step 5: Test in the existing Node UI harness and commit.** Run the listed tests plus `node --test tools/admin_provider_model_rows.test.mjs`; commit `feat(ui): show provider family offerings independently`.

## Task 14: Routing Combos UI and explicit fallback authoring

**Files:**
- Modify: `internal/admin/ui/html/dialogs/combo_editor.html`
- Modify: `internal/admin/ui/html/pages/combos.html`
- Modify: `internal/admin/ui/js/12_combo_catalog.js`
- Modify: `internal/admin/ui/js/12_combos.js`
- Modify: relevant `41_pages_combos.css`, `96_workflows.css`
- Test: `tools/admin_combo_isolation.test.mjs`, combo-specific Node tests, browser script

**Step 1: Add failing combo UI tests.** Same raw model in two families produces two separate entries; multiple accounts in one family produce one choice; selecting `or/model` stores family ID; old exact instance entries display as instance pins; drag/order and disabled state survive; candidate preview never lists another family for an entry.

**Step 2: Update picker/entry model.** Group choices by immutable family identity and show canonical qualified ID, family label, available instance/account count, access summary, and uncertainty when child offerings differ. Add one entry per family/model, not per account.

**Step 3: Make cross-family fallback explicit.** The operator adds each family/model as a separate ordered combo entry. Clearly label automatic/default entries only where preserved as legacy drafts. Route preview explains which family and instance/account set each entry will try.

**Step 4: Represent the free route and emergency route visibly.** Show the managed free-model combo and edit its explicit family/model order. Emergency fallback selects an explicit combo target and is not a hidden “try any free provider” switch. Existing configs requiring conversion are routed to migration review.

**Step 5: Run UI and combo integration tests and commit.** Commit `feat(ui): author explicit family routing combos`.

## Task 15: Admin migration review UI and operator guidance

**Files:**
- Create or extend: provider-family migration panel under `internal/admin/ui/html/pages/providers.html` or a focused dialog
- Modify: `internal/admin/ui/js/19_provider_setup.js` and/or provider page owner JS
- Create: `internal/admin/ui/js/23_provider_family_migration.js` if the manifest's ordering and ownership favor a separate file
- Modify: provider UI CSS and `internal/admin/ui_manifest.go`
- Modify: `docs/api-configuration.md`, `docs/model-api.md`, and migration/release notes only in the implementation phase
- Test: provider-family migration Node/browser tests and UI manifest tests

**Step 1: Add review UI tests.** Show counts of applied, unresolved, and failed mappings; each unresolved raw ID lists qualified family choices and price/access/account evidence; each ambiguous legacy combo lists current order evidence; secrets are absent; dismiss/reopen preserves pending server state.

**Step 2: Implement review/apply/retry flow.** Load dry-run on demand. Require a deliberate choice for unresolved defaults or combo expansion. Show immutable family IDs so same-name/different-endpoint records are distinguishable. Apply only submitted choices and present server validation errors inline.

**Step 3: Document new routing rules and migration.** Explain family aliases, bare-model defaults, account/instance selection within a family, strict fail-closed behavior, explicit combo fallback, legacy instance pin preservation, and how to resolve migration warnings.

**Step 4: Verify accessibility/i18n and commit.** Ensure keyboard/focus behavior, labels, status announcements, English/Chinese strings, dark/light and mobile layouts. Commit `feat(ui): review provider family migration and defaults`.

## Task 16: Cross-protocol regression matrix and full verification

**Files:**
- Add/modify: `internal/integration/provider_family_routing_test.go`
- Modify: existing namespace, alias, combo, fallback, and UI tests as required
- Modify: `tools/admin_provider_setup_verify.mjs` or a new family end-to-end browser verifier
- Update: route/UI golden files and docs only where the accepted contract changes

**Step 1: Build a controlled multi-family fixture.** Use two providers with the same raw model ID and deliberately different upstream model mappings, pricing, context/thinking capabilities, enabled state, and account health. Add two accounts/connections to one instance and a second instance explicitly in the same family. Never call a live third-party provider.

**Step 2: Verify all request protocols.** For chat, Responses, Anthropic, Gemini, streaming and non-streaming: qualified family A only reaches family A; qualified family B only reaches B; bare raw ID reaches exactly its configured default family; unavailable/default-missing requests do not contact a sibling family; only a combo ordered A→B calls both in that order. Verify correct upstream model map and account identity.

**Step 3: Verify policy/control paths.** Test fallback chain same-family restriction, aliases, exclusions, free route, disabled/delisted offering, free-only/paid-only eligibility, provider priority/weights, cooldown, budgets, egress, request logging, preview, cancellation, bootstrap retry, and streaming retry for hidden cross-family escape.

**Step 4: Verify migration and restart.** Start from pre-feature fixtures, run dry-run, apply resolvable items, review ambiguous items, restart, retry a failed journal, and ensure family IDs/prefixes/defaults/combo entries remain stable. Assert same-name custom endpoints are separate unless explicitly grouped.

**Step 5: Run project gates.** At minimum:

```bash
gofmt -w $(git diff --name-only -- '*.go')
git diff --check
go test -mod=readonly -count=1 ./...
go test -race -mod=readonly -count=1 ./internal/providers ./internal/store/providerfamilies ./internal/models ./internal/routing ./internal/combos ./internal/admin ./internal/integration
go vet -mod=readonly ./...
node --test tools/*.test.mjs
node tools/i18n_check.js
```

Run repository admin UI contracts, `node website/scripts/validate-site.mjs` only if website metadata is touched, and the authenticated browser verification at the supported desktop/mobile sizes. Run the full Go race suite if CI's known runtime budget allows; otherwise use full unit suite plus targeted race suite and Windows CI race gate.

**Step 6: Final review and commit.** Review every diff for silent family inference, alias remapping, policy leakage, secrets, and hidden cross-family retries. Verify clean working tree and all tests. Request a separate code review before release work. Commit `test(routing): verify provider family isolation end to end`.

## Deferred release work

This implementation plan does not authorize publishing, tagging, pushing, or changing release metadata. After implementation and review, ask separately whether the user wants a build/release. Live third-party inference is not required; controlled-upstream evidence is the regression gate.
