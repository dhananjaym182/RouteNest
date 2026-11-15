# ExtremeRouter to RouteNest: current comparison and adaptation roadmap

**Comparison date:** 2026-11-14  
**RouteNest:** `/home/dhan3713/RouteNest`, HEAD `6b44af29d15e1864835b5f2f3b24ffbab172f0ad`  
**ExtremeRouter:** `/home/dhan3713/extremerouter`, HEAD `b7e896bb8f46ac3ca03783eafd9ba304a4976ac2`

Both working trees were clean when the HEADs were recorded. This is a source review at those exact commits. No browser run, live-provider probe, benchmark, or code implementation was performed. README claims are not used as sole evidence.

Focused verification after drafting passed with the required Go toolchain:

- `GOTOOLCHAIN=go1.26.11 go test -mod=readonly -count=1 ./internal/httpapi ./internal/accounts ./internal/routing ./internal/providers ./internal/providerstate ./internal/budget ./internal/requestlog ./internal/modelcatalog ./internal/compaction ./internal/combos`
- `node --test tools/ci_contracts.test.mjs tools/gen-provider-presets.test.mjs`

The default local Go 1.26.10 installation correctly refused the Go 1.26.11 module before the explicit toolchain override. Browser verification remained in GitHub Actions as required.

## Executive verdict

RouteNest should **not become a Go clone of ExtremeRouter**. It already has the stronger core for a security-sensitive, free-first gateway: durable fail-closed accounting and scoped availability evidence, controlled model import, route-specific access classes, deterministic ordered fallback, a materially stronger admin-security model, a small embedded runtime, commit-bound attested releases, and loopback-first deployment defaults.

The useful adaptation is narrow:

1. **Adopt now, before expanding features:** fix protocol and request-safety gaps. RouteNest's Responses stream must keep parallel/interleaved tool calls separate; HTTP 200 must not become semantic success before malformed, empty, incomplete, or provider-error output is classified; output-token limits need one candidate-specific calculation; unsupported images must not disappear silently; and inference routes need finite default body limits with `413` responses.
2. **Adopt now:** named/scoped client keys, per-key model ACLs, and per-key plus global inbound rate/concurrency admission. Adapt ExtremeRouter's identity/ACL and lease ideas, but preserve RouteNest's fail-closed storage behavior and improve on ExtremeRouter's fail-open ACL lookup and process-local-only limits.
3. **Adopt now:** bounded health/latency observations and capability provenance/drift reporting. Metrics should initially be observational; capability drift should be advisory and human-reviewed. Add proactive quota readers and capability-aware planning only through existing typed seams and only when evidence is verified.
4. **Evaluate next:** server-authoritative route simulation, exact deterministic opt-in tool-result compression, richer usage/cost analytics backed by scalable storage, coherent backup/restore, attested headless/OCI artifacts, and a local-only client configuration helper with backups, durable atomic replacement, rollback, and no secret disclosure.
5. **Defer:** an additional circuit-breaker state machine unless metrics prove that existing scoped durable observations, cooldowns, and recovery probes permit damaging retry storms. Add only the missing probe-lease behavior, not a second competing health authority.
6. **Defer modalities until demand:** embeddings, image, audio, speech, search, and video require separate product demand, protocol contracts, budget semantics, and privacy review.
7. **Avoid:** web-cookie/session capture, browser debugging/cookie extraction, anti-bot bypass, MITM root CAs, generic TLS impersonation, client/tool cloaking or identity spoofing, and semantic near-match response caching.

The recommendation is therefore **selective convergence, not parity**.

## Evidence conventions and scoring

- `RN:` means the RouteNest checkout at the HEAD above.
- `ER:` means the ExtremeRouter checkout at the HEAD above.
- Scores are 1-5. For **value** and **differentiation**, 5 is best/highest. For **risk** and **effort**, 5 is worst/highest.
- “Implemented” means present in current source, not live-verified in this review.

## Current baseline

### 0. Protocol correctness and request safety

**RouteNest now**

- The Responses streaming emitter stores one scalar function call (`CallID`, `CallName`, one argument builder) and assigns every tool call output index `1`. Parallel or interleaved calls can therefore merge IDs, names, and arguments (`RN: internal/protocol/responses/stream.go:53-60,88-115,135-145`). Its current test covers one fragmented call only (`RN: internal/protocol/responses/stream_test.go:92-135`).
- Neutral dispatch marks any HTTP 200 as success before the downstream protocol parser proves that the body is valid or useful (`RN: internal/dispatch/executor.go:238-247,285-316`). The non-stream chat handler can discover malformed JSON only after the candidate was selected, when fallback is no longer available (`RN: internal/proxycore/chat_nonstream.go:14-22`).
- Output-token handling clamps the requested/default value against the logical model's output limit, but not one selected provider's ceiling, estimated input size, remaining context, reserved headroom, or reasoning budget (`RN: internal/routing/request_body.go:18-44`).
- Anthropic image blocks are accepted by the decoder and then silently omitted during OpenAI conversion (`RN: internal/protocol/anthropic/convert.go:159-180`). Unsupported media must produce a typed refusal or route only to a proven-capable native adapter; silent data loss is not compatibility.
- `MaxRequestBodyBytes` defaults to zero, which disables the cap, and an oversized body currently surfaces as the handler's ordinary `400` decode error instead of `413 Payload Too Large` (`RN: internal/config/proxy.go:54-55,75-92`; `RN: internal/proxycore/body_limit.go:3-18`).

**ExtremeRouter patterns worth adapting**

- Its shared Responses accumulator correlates fragmented calls by output index, item ID, and call ID and protects exactly-once terminal assembly (`ER: open-sse/translator/concerns/responsesAccumulator.js:1-22,45-78,95-138,168-215`). Hostile-order tests cover all additions before interleaved deltas and multiple calls through the Claude conversion path (`ER: tests/unit/responses-parallel-tool-calls.test.js:70-149`).
- It separates finalized attempt evidence, semantic classification, and pure operational policy. HTTP status alone cannot establish logical success (`ER: open-sse/utils/canonicalClassification.js:1-16,18-47,65-115`; `ER: open-sse/utils/canonicalPolicy.js:1-21,29-149`).
- Its token-budget resolver calculates one effective value from client, model, provider, router, context, input, reserve, and reasoning constraints and reports infeasibility instead of fabricating capacity (`ER: open-sse/services/tokenBudget.js:1-35,82-115,118-143,164-223`).
- Chat requests have a finite 10 MiB read limit before JSON parsing (`ER: src/sse/handlers/chat.js:162-179`). RouteNest should use smaller route-specific defaults where practical, not copy one number blindly.

**Assessment:** these are correctness and defensive-safety prerequisites, not feature parity. They should land before advanced routing, caching, or new modalities.

### 1. Client identity and inbound admission

**RouteNest now**

- Client credentials are raw strings in `AccountPool.Keys`; there is no key ID, name, active flag, scope, ACL, or per-key limit (`RN: internal/domain/account.go:70-90`).
- Generation uses 256 bits of OS entropy and publishes only after durable persistence (`RN: internal/accounts/client_keys.go:15-16,49-92`). Final-key deletion has explicit confirmation and elevated-authorization guards (`RN: internal/accounts/client_keys.go:95-140`).
- Public authentication takes one detached key snapshot, fails closed when storage fails, but intentionally treats an empty key list as open access (`RN: internal/httpapi/auth.go:17-25,40-73`).
- The admin list endpoint returns the configured raw key strings, so the future key design should change listing to ID/name/prefix only (`RN: internal/adminapi/keys.go:47-59`).
- Provider RPM/daily/token budgets are **upstream provider controls**, not inbound client protection (`RN: internal/budget/backend.go:22-33,77-140`).

**ExtremeRouter now**

- API-key records have `id`, `name`, `machineId`, `allowedModels`, active state, and creation time (`ER: src/lib/db/repos/apiKeysRepo.js:5-15,40-58`).
- Exact model and provider-prefix ACL rules exist (`ER: src/sse/utils/modelAccess.js:5-10,25-59`). Combo authorization expands and checks all leaves, closing the obvious combo-name bypass (`ER: src/sse/services/comboExecutionPolicy.js:24-54,57-67`).
- A token bucket limits by API key or peer IP, but defaults are global environment settings, state is in memory, and errors are designed to fail open (`ER: src/sse/utils/rateLimiter.js:1-19,23-60`).
- Concurrency admission is currently combo-specific, with per-principal and global counts and response-body/cancel release (`ER: src/sse/services/comboAdmission.js:3-26,29-52`).
- Important non-copyable flaw: an ACL lookup error becomes `null`, and `null` skips ACL enforcement (`ER: src/sse/utils/modelAccess.js:13-22,25-40`). The chat handler likewise converts a DB lookup error to `null` before authorization (`ER: src/sse/handlers/chat.js:257-278`). RouteNest must fail closed instead.

**Gap:** RouteNest needs a first-class client principal and inbound admission layer. ExtremeRouter contains useful patterns, but not the complete safe target.

### 2. Reliability, health, latency, cooldown, and recovery

**RouteNest now**

- Recent provider/model outcomes track success and successful-call average latency in a bounded 24-sample, one-hour in-memory ring (`RN: internal/providers/quality.go:10-35,53-84`). Candidate ordering can use success rate, then average latency (`RN: internal/routing/candidates.go:282-302`).
- The health view already combines durable budget state, cooldowns, configured-limit blocks, recovery time, recent outcomes, and average latency (`RN: internal/providers/health.go:12-42,83-127,129-188`).
- Availability evidence is scoped by provider, credential, model, and egress and carries source/confidence (`RN: internal/domain/provider_system.go:65-89,91-151`). Active evidence blocks only matching scopes (`RN: internal/providerstate/store.go:70-105`).
- Durable availability construction fails if hydration or expiry persistence fails (`RN: internal/providerstate/store.go:54-67`). Recovery uses revision-guarded deterministic probes and durably defers failed probes (`RN: internal/providerstate/recovery.go:22-58`).
- Budget admission is atomic and idempotent; cached snapshots never authorize hard-limited work during an outage (`RN: internal/budget/store.go:47-60,104-186,230-263`). Fail-open requires a separate explicit acknowledgement; otherwise policy normalizes to fail closed (`RN: internal/config/runtime_state.go:34-67,70-83`).

**ExtremeRouter now**

- The health monitor adds a configurable rolling window, bounded samples, success rate, average latency, p50/p95/p99, and last-error data (`ER: open-sse/services/healthMonitor.js:1-18,69-105,153-212`). Its state resets on restart (`ER: open-sse/services/healthMonitor.js:8-10`).
- The circuit breaker has CLOSED/OPEN/HALF_OPEN states, rolling failure thresholds, one or more atomic probe slots, proxy-aware keys, and manual reset; it is intentionally in memory (`ER: open-sse/services/circuitBreaker.js:1-24,36-43,110-149,191-248`).
- Account fallback has status/text rules, backoff, model locks, and cooldown filtering (`ER: open-sse/services/accountFallback.js:15-57,176-245,249-285`).

**Assessment:** p95/p99 and error-class metrics add observability. A second breaker authority does not automatically add safety: RouteNest's durable, exact-scope evidence and revision-guarded recovery are stronger than a restart-cleared provider-level breaker. Breaker work is justified only if it prevents a measured class of repeated transient attempts that current observations do not suppress.

### 3. Context management and tool-result compression

**RouteNest now**

- Existing compaction is semantic summarization plus deterministic truncation for context pressure; it may invoke a model (`RN: internal/compaction/compact.go:22-37,39-70,194-264`).
- Anthropic context-management support can clear older tool uses and marks unsupported edits rather than claiming them (`RN: internal/compaction/context_management.go:119-199,203-298`).
- This is not the same as a cheap, per-tool-result structural compressor.

**ExtremeRouter now**

- RTK mutates recognized OpenAI, Responses, Claude, and Kiro tool-result shapes; it preserves error tool results (`ER: open-sse/rtk/index.js:7-22,25-87,90-117`).
- It compresses only within size bounds and falls back to the original if output is empty, grows, or a filter throws (`ER: open-sse/rtk/index.js:120-145`; `ER: open-sse/rtk/applyFilter.js:1-14`).
- Some filters are predictably lossy: numbered-file output keeps head/tail (`ER: open-sse/rtk/filters/readNumbered.js:1-21`), while generic logs collapse duplicate lines and hard-cap output (`ER: open-sse/rtk/filters/dedupLog.js:1-41`). Auto-detection applies that generic fallback to almost any five-line output (`ER: open-sse/rtk/autodetect.js:30-77`).

**Assessment:** adopt only a strict, opt-in deterministic subset. Do not silently run generic deduplication or semantic truncation under the label “compression.”

### 4. Usage, cost, and storage

**RouteNest now**

- Request records already carry provider/account/connection attribution, prompt/output/cached/total tokens, duration, TTFT, throughput, combo attempts, and planner exclusions (`RN: internal/domain/requestlog.go:32-75`).
- Usage finalization ties token accounting to a durable admission ID and uses an idempotent event ID (`RN: internal/requestlog/request_logs.go:186-228`).
- Operational history is capped at 5,000 entries/30 days, but every append sorts/prunes and rewrites one full JSON array (`RN: internal/requestlog/request_logs.go:20-24,61-90,103-111`; `RN: internal/store/requestlog/store.go:30-37`).
- There is no model price provenance or estimated cost field in the request record.

**ExtremeRouter now**

- Usage aggregates requests/tokens/cost by provider, model, account, hashed API key, and endpoint (`ER: src/lib/db/repos/usageRepo.js:112-169`).
- History, daily rollup, and lifetime counters are updated in one SQLite transaction; cost is calculated before insertion (`ER: src/lib/db/repos/usageRepo.js:328-405`).
- Retention pruning is throttled and configurable (`ER: src/lib/db/repos/usageRepo.js:15-20,60-80`). The native SQLite adapter checkpoints WAL periodically (`ER: src/lib/db/adapters/betterSqliteAdapter.js:4-27,29-54`).

**Assessment:** RouteNest has stronger enforcement receipts; ExtremeRouter has the richer analytics read model and better high-volume storage shape. Analytics must remain downstream of, and unable to authorize, budget admission.

### 5. Capability provenance and drift

**RouteNest now**

- Offerings carry access class, tier signal/time, context/output, thinking levels, and input/output modalities (`RN: internal/domain/model_offering.go:3-29`). Access is route-specific and unknown/unverified free-tier routes do not qualify for free-only routing (`RN: internal/domain/access.go:5-38`).
- Provider definitions have manual/imported provenance and tri-state support capabilities (`RN: internal/providerreg/registry.go:1-11,25-29,35-67,82-131`).
- Model capability fields themselves do not yet carry per-field source, confidence, observation time, or expiry.
- Background provider catalog checks mark delisting only after repeated authoritative absence and queue additions for review rather than importing silently (`RN: internal/providers/model_sync.go:3-12,92-125,152-219`).

**ExtremeRouter now**

- Capability resolution explicitly labels source and confidence; verified exact entries, inferred registry/pattern/catalog evidence, and unknown defaults are distinct (`ER: open-sse/providers/capabilities.js:744-771,851-873,876-963`).
- The dynamic catalog validates schema and bounds, keeps last-known-good data, swaps snapshots by reference, and tracks sync/validation freshness (`ER: open-sse/providers/catalogSource.js:17-24,28-83,86-113,116-154`).
- A read-only drift tool reports mismatches, stale keys, and missing entries, and treats weaker sources as advisory (`ER: scripts/audit-capabilities.mjs:1-45,107-141,245-315`). A weekly workflow uploads an advisory report rather than gating releases (`ER: .github/workflows/capability-drift.yml:1-9,11-23,35-62`).

**Assessment:** this is a good conceptual adaptation. Keep entitlement/access evidence separate from model-feature evidence, and do not import ExtremeRouter's large hand-written tables wholesale.

### 6. Local client configuration

**RouteNest now**

- Quick Start generates copyable Claude, Cline, OpenAI, and curl snippets with a placeholder key; it does not mutate client files (`RN: internal/admin/ui/js/15_quickstart.js:59-105`).
- RouteNest already has durable atomic replacement with temp-file permissions, file sync, rename, directory sync, and explicit post-replacement uncertainty (`RN: internal/platform/atomic.go:45-67,70-134`).

**ExtremeRouter now**

- It has convenient client-specific writers, but the shared JSON helper directly calls `writeFile`; it does not back up or atomically replace (`ER: src/lib/cliTools.js:111-136`).
- Tolerant reads turn both missing and unparseable data into `null` (`ER: src/lib/cliTools.js:111-121`), and some routes then start from `{}`, creating an overwrite risk (`ER: src/app/api/cli-tools/opencode-settings/route.js:77-100,133-143`).
- The Codex helper writes the raw key into `auth.json` (`ER: src/app/api/cli-tools/codex-settings/route.js:147-162`).

**Assessment:** implement a safer local-only design from RouteNest primitives; do not port these HTTP routes directly.

### 7. Modalities

- RouteNest currently exposes chat completions, Anthropic messages/token counting, and Responses (`RN: internal/proxycore/server.go:361-403`).
- ExtremeRouter has handlers for chat, embeddings, fetch, image, search, STT, TTS, and video (`ER: src/sse/handlers/`). Its embeddings handler demonstrates separate body limits, rate limits, ACL, credential fallback, and refresh requirements (`ER: src/sse/handlers/embeddings.js:25-89,91-163`).
- Breadth is real, but it is not free: each modality needs its own request limits, ACL vocabulary, usage units, storage/privacy rules, provider tests, and failure semantics.

## Where RouteNest already exceeds ExtremeRouter

### Compact binary and runtime

RouteNest embeds the admin UI into the executable (`RN: internal/admin/admin_html.go:12-22,24-51`) and its server container builds one CGO-disabled Go binary copied into a minimal runtime (`RN: Dockerfile:1-16,27-29`). ExtremeRouter's normal container carries a Next standalone server, static assets, `open-sse`, MITM code, and selected `node_modules` (`ER: Dockerfile:19-43,45-57`), with a large Next/React/runtime dependency set (`ER: package.json:25-39,41-83`). ExtremeRouter also offers Node SEA executables (`ER: .github/workflows/exe-publish.yml:1-9,25-79`), so this is an architectural/runtime-footprint advantage, not a claim based on measured artifact bytes.

### Admin RBAC, SSO, recovery, and CSRF

RouteNest defines distinct viewer/provider/credential/security/break-glass roles and permissions (`RN: internal/adminauth/permissions.go:9-29,41-63`). It supports OIDC and SAML configurations with role mapping and secret references (`RN: internal/adminsso/types.go:21-52,65-95,99-171`), constant-time CSRF validation (`RN: internal/adminauth/csrf.go:9-24`), same-origin plus per-route CSRF/permission enforcement (`RN: internal/admin/security_http.go:40-109`), offline break-glass recovery (`RN: internal/adminauth/recovery.go:9-17,48-72`), and rotating single-use recovery codes that revoke sessions/devices (`RN: internal/adminauth/recovery_code.go:78-140`).

ExtremeRouter has password/JWT and OIDC functionality, but the inspected dashboard session is a single authenticated JWT with a password fallback (`ER: src/lib/auth/dashboardSession.js:9-23,32-57,74-81`), and its route guard is path/method based rather than a comparable role-permission system (`ER: src/dashboardGuard.js:21-86,188-237`). RouteNest's administration boundary is materially stronger and should not be replaced by the simpler pattern.

### Durable fail-closed budget/accounting and scoped availability evidence

RouteNest persists admission receipts and token events, checks replay identity, and records UTC windows (`RN: internal/budget/backend.go:77-140,246-312`). Its outage policy defaults to fail closed and requires explicit acknowledgement for fail open (`RN: internal/config/runtime_state.go:34-67`). Availability evidence is durable, source/confidence tagged, and scoped down to provider/credential/model/egress (`RN: internal/domain/provider_system.go:65-151`; `RN: internal/providerstate/store.go:54-105,172-215`).

ExtremeRouter's general rate limiter explicitly fails open and is process-local (`ER: src/sse/utils/rateLimiter.js:7-13,23-60`); its breaker state also intentionally resets on restart (`ER: open-sse/services/circuitBreaker.js:17-24`). Those are useful UX protections, not substitutes for RouteNest's accounting authority.

### Controlled model import and access classes

RouteNest classifies discovered models, produces an in-memory preview, and writes only administrator-approved additions/tier changes (`RN: internal/providers/model_import.go:1-7,66-87,123-183,181-260`). Unknown access is not free, and free-tier access requires verified allowance (`RN: internal/domain/access.go:5-38,41-52`). ExtremeRouter has richer capability metadata, but its registry `category` remains a provider/UI classification (`ER: open-sse/providers/schema.js:5-25`). RouteNest should retain this stronger entitlement separation.

### Deterministic ordered combos

RouteNest executes entries in configured order, records every skip/failure/success, truncates at most once per run, stops on deterministic failures, and makes out-of-combo emergency fallback opt-in (`RN: internal/combos/combos_execution.go:348-456,458-497`). Its fallback planner concatenates models in chain order and assigns stable attempt order (`RN: internal/routing/candidates.go:468-497`). ExtremeRouter offers more strategies and may capability-reorder/expand a combo before execution (`ER: src/sse/handlers/chat.js:101-148`); RouteNest's narrower ordered contract is easier to reproduce and attest.

### Commit-bound, checksumed, attested releases

RouteNest validates tag/commit ancestry, derives deterministic timestamps, builds with `-trimpath`, creates deterministic archives, emits SPDX SBOMs, verifies exact asset sets and SHA-256 checksums, then attests subjects before creating a draft release (`RN: .github/workflows/build.yml:34-79,144-184,198-233,240-276,299-367,387-464`). ExtremeRouter's executable workflow has a quality gate and smoke test, but the inspected release step uploads with `--clobber` and shows no checksum/SBOM/attestation stage (`ER: .github/workflows/exe-publish.yml:21-79,112-134`). RouteNest should preserve its stronger immutable-artifact posture.

### Secure default binding

The native RouteNest server defaults to `127.0.0.1` (`RN: main.go:108-116`), rejects non-loopback administration without explicit trusted-proxy mode/CIDRs (`RN: internal/admin/security.go:149-190`), and the supplied Compose file publishes only on host loopback (`RN: docker-compose.yml:6-9`). ExtremeRouter's production container sets `HOSTNAME=0.0.0.0` (`ER: Dockerfile:27-31`), although it compensates with remote API and local-only route gates (`ER: src/dashboardGuard.js:88-151,188-237`). RouteNest's bind posture is safer by default.

## Reconciliation of the historical RouteNest documents

| Historical recommendation | Current status | Reconciliation |
|---|---|---|
| Repair missing deterministic-400 helper and tool sanitizer (`docs/cline2api-extremerouter-audit.md:169-186`) | **IMPLEMENTED / historical tree stale** | Current modular source contains `IsDeterministicRequestError` (`RN: internal/routing/errors.go:50-67`) and `SanitizeToolsForUpstream` (`RN: internal/proxycore/proxy.go:161`). Do not reapply old Cline2API patches. |
| Add explicit access classes and deny unknown in free-only mode (`docs/extremerouter-9router-audit-plan.md:54-63,156-163`) | **IMPLEMENTED** | Route-specific enum and verified free-tier rule exist (`RN: internal/domain/access.go:5-38`). |
| Build controlled preview/approve per-model classification (`docs/cline2api-extremerouter-audit.md:403-436`) | **IMPLEMENTED** | Preview and approved apply are current behavior (`RN: internal/providers/model_import.go:123-183,181-260`). |
| Generate curated provider presets and deduplicate imports (`docs/cline2api-extremerouter-audit.md:274-291`) | **IMPLEMENTED** | Deterministic generator excludes unsafe/non-chat/dead entries (`RN: tools/gen-provider-presets.mjs:1-17,25-31,54-99,138-188`); RouteNest's notice records 90 derived definitions (`RN: THIRD_PARTY_NOTICES.md:15-44`). |
| Generalize provider login beyond Cline (`docs/cline2api-extremerouter-audit.md:348-376`) | **PARTLY IMPLEMENTED; broad old order stale** | Data-driven device/RFC8628/state-poll/Qoder specs now exist (`RN: internal/deviceflow/spec.go:8-44,46-149`). Browser-token and subscription-session flows remain deliberately absent and should not be treated as parity debt. |
| Add capability metadata/catalog validation (`docs/cline2api-extremerouter-audit.md:156-163,189-190`) | **PARTLY IMPLEMENTED** | Modalities/limits/thinking and controlled refresh exist, but per-field provenance/confidence and an advisory drift audit remain useful. |
| Add pricing/cost accounting (`docs/cline2api-extremerouter-audit.md:156-163`) | **NOT IMPLEMENTED; still useful** | RouteNest has token accounting, not price provenance or cost analytics. Evaluate after client identity and scalable storage. |
| Port a dedicated circuit breaker (`docs/extremerouter-9router-audit-plan.md:65-86`) | **STALE AS A BLANKET RECOMMENDATION** | RouteNest now has durable scoped observations and recovery probes. Add breaker semantics only for a measured behavior not covered by that authority. |
| Copy combo fallback/round-robin (`docs/reusable-pieces.md:39-60,207-214`) | **MOSTLY STALE** | Ordered fallback, pinning, cooldowns, accounting, and stream fallback already exist. Fusion/swarm/smart routing are separate products, not missing fundamentals. |
| Treat the RTK pipeline as a “strong first copy” (`docs/reusable-pieces.md:39-43,207-211`) | **UNSAFE IF COPIED WHOLESALE** | Strict structural filters are candidates; generic dedup/smart truncation and auto-detection are too broad for default-on gateway mutation. |
| Treat 38 web-cookie providers as a separate future project (`docs/PROVIDER-GAP-ANALYSIS.md:260-274`) | **UNSAFE / superseded: AVOID** | Do not create that project. Session capture, web protocol reverse engineering, browser debugging, and anti-bot work are explicitly outside RouteNest's trust model. |
| “Nothing integrated” and 109 presets (`docs/PROVIDER-GAP-ANALYSIS.md:1-10,30-47`) | **STALE** | Current source has a manual/imported registry, controlled import, multiple login flows, and 90 ExtremeRouter-derived definitions. Historical live-probe results should not be treated as current evidence. |
| Broad provider-copy guidance (`docs/reusable-pieces.md:62-123`) | **STALE / curate only** | The generator and manual overrides are now the controlled path. A provider is not admissible merely because ExtremeRouter labels it free/free-tier. |

## Ranked candidate scorecard

| Rank | Candidate | Value | Risk | Effort | Differentiation | Decision |
|---|---|---:|---:|---:|---:|---|
| **Adopt now** | Parallel/interleaved Responses tool-call correctness | 5 | 1 | 2 | 4 | Prevent argument/identity corruption with a bounded map-based accumulator and hostile-order tests. |
| **Adopt now** | Canonical semantic outcome and pure fallback policy | 5 | 2 | 3 | 4 | A malformed, empty, incomplete, cancelled, or provider-error HTTP 200 must not become success. |
| **Adopt now** | Candidate-specific canonical token budget | 5 | 2 | 3 | 3 | Combine client/model/provider/router/context/reasoning ceilings without silently widening requests. |
| **Adopt now** | Finite per-route request body limits and typed `413` | 5 | 1 | 1 | Close an avoidable memory-amplification path before adding modalities. |
| **Adopt now** | Named/scoped client-key records and one-time secret display | 5 | 2 | 3 | 4 | Foundation for policy, audit, limits, and analytics. Preserve fail-closed snapshots. |
| **Adopt now** | Per-key model/endpoint ACL, including expanded combo leaves | 5 | 2 | 3 | 4 | Close least-privilege gap; never copy ER's ACL lookup fail-open. |
| **Adopt now** | Per-key and global inbound RPM/burst/concurrency | 5 | 2 | 3 | 4 | Protect shared free quota; separate from provider budgets. Lease streams until EOF/cancel. |
| **Adopt now** | Bounded latency percentiles/error-class metrics | 4 | 1 | 2 | 2 | Add p95/p99 and sample confidence beyond current average; observational first. |
| **Adopt now** | Capability source/confidence/freshness plus advisory drift audit | 4 | 1 | 3 | 4 | Prevent silent stale limits/modalities while preserving human authority. |
| **Evaluate next** | Capability-aware planning and proven proactive quota readers | 4 | 2 | 3 | 4 | Route only on verified requirements/evidence; unknown never means supported or zero. |
| **Evaluate next** | Server-authoritative route/combo simulation | 4 | 1 | 2 | 3 | Reuse the pure planner so preview and runtime cannot drift; label snapshot time and assumptions. |
| **Evaluate next** | Strict deterministic tool-result compression, default off | 4 | 2 | 3 | 3 | Save context without a model call; ship only after golden/idempotence tests. |
| **Evaluate next** | Usage/cost analytics with scalable indexed storage | 4 | 2 | 4 | 3 | Needed for per-key accountability and costs; price unknown must remain unknown. |
| **Evaluate next** | Coherent backup/restore and pre-upgrade snapshots | 5 | 3 | 4 | 4 | Coordinate all state files, manifests, checksums, reauthentication, dry-run restore, and rollback. |
| **Evaluate next** | Attested headless binaries and multi-architecture OCI images | 4 | 2 | 3 | 3 | Reuse RouteNest's SBOM/provenance discipline; do not publish mutable, unattested `latest` only. |
| **Evaluate next** | Safe local client-configuration helper | 3 | 2 | 3 | 3 | High onboarding value if local-only, backed up, atomic, reversible, and secret-safe. |
| **Defer** | Explicit half-open breaker/probe leases | 2 | 3 | 3 | 1 | Implement only if metrics show retry storms beyond durable cooldown/evidence behavior. |
| **Defer** | Embeddings | 2 | 2 | 3 | 2 | First optional modality only with concrete demand and at least one supported provider. |
| **Defer** | Image/audio/STT/TTS/search/video | 1 | 3 | 4 | 1 | Separate products and risk models; no catalog-parity work. |
| **Defer** | Fusion, swarm, semantic smart routing | 1 | 4 | 5 | 1 | Multiply calls/cost and weaken deterministic routing; no demonstrated need. |
| **Avoid** | Web-cookie/browser capture and anti-bot stack | 1 | 5 | 5 | 0 | Credential, ToS, account-ban, fragility, and support risk. |
| **Avoid** | MITM CA, generic TLS impersonation, cloaking/spoofing | 1 | 5 | 5 | 0 | Violate RouteNest's intended trust boundary. |
| **Avoid** | Semantic near-match response cache | 2 | 5 | 3 | 0 | Similar prompts are not equivalent; stale/wrong-answer and confidentiality risk. |

## Phased roadmap and acceptance criteria

### Phase 0A: Protocol correctness and request safety

Deliverables:

- Replace the scalar Responses `StreamState` tool fields with bounded entries keyed by output index and aliased by item/call ID. Preserve arrival order and emit each addition, argument stream, completion, and terminal event exactly once.
- Add provider-neutral finalized evidence and a pure classifier/policy for success, transport failure, provider failure, empty output, incomplete output, and cancellation. Protocol parsers report evidence; they do not own retry/cooldown policy.
- Calculate output-token budget after candidate selection from the explicit client request, verified offering/provider ceilings, conservative input estimate or exact count, context reserve, router cap, and reasoning budget. Unknown evidence cannot widen a limit; an explicit small client limit stays small.
- Reject or natively preserve unsupported media. Never flatten an image/audio/document block into absence or placeholder text.
- Establish finite defaults for chat, Messages, Responses, token-count, and future modality bodies. Return protocol-appropriate `413` and stop reading after the cap.

Acceptance/tests:

- Four interleaved tool calls with all additions before deltas retain distinct IDs, names, indexes, and parseable argument JSON; sequential, duplicate-terminal, orphan-delta, and terminal-snapshot-only cases also pass.
- Empty/usage-only/malformed/provider-error HTTP 200 responses can fall through before semantic commitment; client cancellation never poisons health; no fallback occurs after output commitment.
- Token-budget table tests cover equal co-limiters, exhausted context, reasoning infeasibility, unknown limits, explicit low limits, and idempotent reapplication.
- Anthropic image input either reaches a proven native-capable adapter unchanged or fails before upstream I/O with a typed unsupported-modality error.
- Boundary, over-limit, chunked, missing-length, malformed JSON, and slow-read body tests return stable errors without allocating the declared body size.

### Phase 0B: Freeze contracts and threat model

Deliverables:

- Define a `ClientPrincipal` contract: stable key ID, display name, redacted prefix, active/revoked state, endpoint scopes, model rules, RPM/burst, maximum concurrent requests, timestamps, and optional expiry.
- Store only a verifier/digest for newly generated high-entropy keys; return raw material once. Never expose raw keys from list/read APIs or logs.
- Define model rules as exact logical model, stable provider namespace prefix, or named combo. No arbitrary regex. Resolve aliases and combos before final authorization.
- Specify that key-store/ACL read errors deny; no-key access must be an explicit public-mode policy rather than an accidental empty slice.
- Keep inbound client limits separate from provider budget receipts and availability observations.

Acceptance/tests:

- A written matrix covers chat, Anthropic, Responses, model listing, health/readiness, and admin isolation.
- Threat tests enumerate missing/inactive/expired/revoked key, corrupt store, combo expansion, alias, provider pin, and concurrent stream cancellation.
- No API response or audit event includes raw secrets.

### Phase 1: Client principals, ACLs, and inbound admission

Implementation shape:

1. Introduce a separate versioned client-key authority rather than expanding `AccountPool.Keys` indefinitely.
2. Migrate legacy raw keys idempotently into named records while keeping them valid; write the new authority durably before switching reads.
3. Authenticate once and attach the principal to request context. Use constant-time verifier comparison.
4. Filter `/v1/models` to the principal's visible logical models. Authorize direct models, aliases, provider-pinned references, and every expanded combo leaf from the same immutable request plan.
5. Add per-principal token-bucket RPM/burst plus a global ceiling. Add per-principal and global concurrency leases for every inference endpoint, not only combos.
6. Hold a streaming lease until body EOF, close, cancel, timeout, or panic; make release idempotent.
7. Return protocol-appropriate `401`, `403`, `429`, `Retry-After`, and bounded remaining-capacity metadata without disclosing other principals.

Acceptance/tests:

- Migration is restart-safe, idempotent, rollback-safe, and preserves all legacy valid keys.
- Create shows raw key once; list/get show only ID, name, prefix, policy, and timestamps.
- ACL storage failure returns a redacted `503`/deny and never becomes “no ACL.”
- Exact and prefix rules cannot match sibling namespaces; provider ID/name collisions cannot bypass rules.
- A combo allowed by name but containing one denied leaf is rejected before any upstream call.
- Rate limits are independent per key; anonymous/public mode has a separate, stricter bucket.
- Concurrency never exceeds configured per-key/global limits under race tests.
- EOF, client disconnect, upstream error, transformation error, timeout, and panic each release exactly once.
- `go test -race` covers authentication snapshot replacement and admission maps.

### Phase 2: Observability, capability drift, and opt-in compression

#### 2A. Health and latency observations

- Extend the existing bounded provider/model quality sample with count, failure class, p50/p95/p99, last failure time, and explicit window.
- Keep credential IDs, URLs, errors, prompts, and secrets out of metric labels.
- Do not change routing for the first release; expose metrics beside existing durable cooldown/block evidence.
- Distinguish “no samples,” “insufficient samples,” and degradation. Never infer provider outage from one slow request.

Acceptance/tests:

- Percentiles use deterministic fixtures for 0, 1, small, and capped sample sets.
- Sample memory is bounded and idle state is evicted.
- Cancellation and deterministic client errors do not count as provider-health failures.
- Existing candidate order is unchanged while the feature is observational.

#### 2B. Capability provenance and drift

- Add per-field `{value, source, confidence, observedAt, validatedAt, expiresAt}` for limits, modalities, tools, reasoning, and thinking levels.
- Precedence: administrator lock > provider-specific verified observation > curated definition > external catalog > family heuristic > unknown. A lower source never overwrites a higher one.
- Keep capability evidence separate from access entitlement and free-only eligibility.
- Add an offline advisory audit artifact and an operator-triggered live audit using registry-allowlisted HTTPS URLs and optional credentials. Never auto-edit definitions.

Acceptance/tests:

- Unknown remains unknown; default safety ceilings are not reported as verified facts.
- Drift output names provider/offering, field, old/new value, both sources, confidence, and timestamps.
- Stale external data cannot widen a manually locked limit or grant a modality.
- Audit output and CI artifacts contain no key, header, URL userinfo, or raw upstream body.

#### 2C. Proactive quota evidence and server-authoritative route simulation

- Implement selected `provideradapters.QuotaReader` adapters only for provider-owned, documented quota surfaces. Cache short-lived redacted snapshots; timeout or parse failure preserves `unknown`, never zero (`RN: internal/provideradapters/adapter.go:72-87`; `RN: internal/providerstate/quota.go:23-41`).
- Turn explicit exhausted/reset evidence into the existing scoped availability model. Never let stale analytics or inferred reset times authorize dispatch.
- Add a read-only admin endpoint that invokes the same `SnapshotAndPlan` or combo planner used by enforced dispatch and returns ordered candidates, exclusions, resolved egress labels, strategy signals, snapshot time, and redacted evidence.
- Route check and combo preview must distinguish current snapshot, assumption, prediction, and guaranteed policy. They do not consume capacity, mutate weighted state, probe providers, or send requests.

Acceptance/tests:

- Quota readers have bounded bodies/timeouts, registry-allowlisted HTTPS targets, credential redaction, and fixtures for supported/unknown/malformed/stale responses.
- Explicit exhausted evidence blocks only its provider/credential/model scope and a later guarded reset cannot erase newer failure evidence.
- Preview output equals enforced planning for the same immutable snapshot, including pins, aliases, combos, free-only policy, budgets, cooldowns, egress, and exclusions.
- Viewer RBAC may read redacted planning facts; no endpoint returns a raw credential, proxy URL, header, or secret-bearing error.

#### 2D. Exact deterministic tool-result compression

- Default off; enable by administrator policy and optionally narrow by client principal.
- Start only with explicitly recognized text shapes and filters with exact golden fixtures (for example, unified diff and numbered file output).
- Preserve tool call/result IDs, message order, roles, non-text blocks, error results, and unknown shapes byte-for-byte.
- Require deterministic, idempotent output: `compress(compress(x)) == compress(x)`.
- Never grow or empty a result. Record only byte/token estimates and filter ID, not content.
- Exclude generic five-line dedup, semantic summarization, and catch-all truncation from the first release.

Acceptance/tests:

- Golden tests cover OpenAI tool messages, Anthropic tool results, Responses function outputs, Unicode, CRLF, malformed blocks, errors, and already-compressed text.
- Disabled mode is a byte-identical no-op across all ingress protocols.
- Every accepted transform is smaller, non-empty, deterministic across runs, and idempotent.
- Failures pass through the original value and emit a redacted counter, not content.

### Phase 3: Analytics storage and safe local client setup

#### 3A. Usage/cost read model

- Benchmark append-only segmented storage versus embedded SQLite; choose on measured write latency, crash recovery, query cost, binary impact, and migration complexity.
- Preserve the durable budget backend as authorization authority. Analytics may lag or fail without granting capacity.
- Index by time, client key ID, provider instance, logical/upstream model, protocol, status class, and request ID.
- Store nullable price/cost with source, currency, unit, and effective timestamp. Unknown price is `unknown`, never zero.
- Add daily rollups, retention policy, cursor pagination, export, and compaction/checkpoint maintenance.
- Hash/redact key identity; do not store prompts, tool outputs, raw headers, or raw keys by default.

Acceptance/tests:

- Migration from JSON is restartable and deduplicates by stable request/event ID.
- Crash/fault tests prove no partial row/rollup pair is published.
- Replayed token events do not double count usage or cost.
- Retention removes detail only after required rollups exist; export is deterministic.
- A pricing update does not silently rewrite historical cost unless an explicit recalculation job records the new provenance.
- Load tests cover substantially more than the current 5,000-record cap and document p95 append/query latency and disk growth.

#### 3B. Coherent backup/restore and distribution

- Define one versioned backup manifest that enumerates every authoritative state file, schema/version, size, mode, checksum, and consistency epoch. Quiesce or snapshot writers before archiving; do not copy a live set opportunistically.
- Require administrator reauthentication for export/restore. Backups contain plaintext provider credentials today, so encrypting/exporting them, filesystem permissions, and operator warnings are part of the contract.
- Restore begins with dry-run validation, preserves the current data directory as a rollback set, atomically installs a complete compatible snapshot, runs readiness/selfcheck, and rolls back on failure.
- Publish versioned headless binaries and multi-architecture OCI images only when they receive the same exact inventory, checksum, SBOM, provenance, immutable-tag, and release-review treatment as desktop artifacts. ExtremeRouter's distribution breadth is useful; its Docker workflow explicitly disables provenance/SBOM and is not the target (`ER: .github/workflows/docker-publish.yml:45-67`).
- Do not add an automatic updater until it can verify provenance, create a coherent backup, replace atomically, run readiness/smoke checks, and restore automatically. Opening the verified release page remains safer meanwhile.

Acceptance/tests:

- Backup/restore round trips every authority and compatibility store with byte-for-byte or documented canonical equivalence; partial, corrupt, wrong-version, disk-full, permission, and interrupted restores leave the old installation usable.
- The manifest rejects missing, extra, duplicate, path-traversal, symlink, checksum-mismatched, and oversized entries.
- Headless archives and OCI images run selfcheck and `/ready`, contain no build secrets, and pass independent checksum, SBOM, and provenance verification on amd64/arm64 targets.
- Release/update tests prove an immutable version is selected explicitly; a mutable `latest` label never chooses an installation payload by itself.

#### 3C. Local-only client configuration helper

- Implement as an explicit local CLI/desktop action, not a remotely callable admin route.
- Support dry-run first, an allowlist of known paths, symlink/ownership checks, strict parse failure, merge preserving unknown fields, timestamped backup, durable atomic replace, and one-command rollback.
- Show a redacted diff and require confirmation. Never log file contents or secrets.
- Prefer environment/keychain references. If a client requires a file secret, obtain explicit consent, enforce private permissions, and write only a newly scoped key, not an admin or provider credential.

Acceptance/tests:

- Missing, malformed, permission-denied, symlink, concurrent-edit, disk-full, rename, and directory-sync faults preserve either the original or a verified complete replacement.
- Backup is created before mutation, mode/owner are preserved, and rollback is atomic.
- Parsing errors never become an empty config overwrite.
- Tests assert stdout/stderr/API/audit logs do not contain the raw key.
- Windows, macOS, and Linux path behavior is tested without launching a browser.

### Phase 4: Reliability gate and demand-gated modalities

**Circuit-breaker decision gate**

Proceed only if Phase 2 metrics demonstrate repeated attempts to the same exact scope during an active transient condition and show material quota/latency harm. If justified:

- Model the breaker as an additional scoped availability observation plus an atomic half-open probe lease.
- Key at least by provider + egress, and by credential/model where evidence is narrower.
- Persist open evidence through the existing runtime-state backend; do not create an unrelated restart-cleared authority.
- Count only network/timeouts, selected 5xx, and carefully justified overload signals. Do not treat deterministic 4xx, cancellation, budget denial, or context pressure as provider failure.

Acceptance/tests:

- Exactly one configured half-open probe runs under concurrency; abandoned probes release.
- A success clears only the guarded evidence revision; newer failure evidence wins.
- Other credentials/models/egresses remain routable when the failing scope is narrow.
- Persistence outage follows the existing fail-closed policy and health remains redacted.

**Modality decision gate**

Add one modality only when there is a named user need, a maintained provider, a protocol contract, ACL scope, body/response size limit, usage unit and budget policy, privacy/retention decision, streaming/cancellation behavior, and conformance fixtures. Embeddings would be the least coupled first candidate; image/audio/video remain deferred.

## Explicitly not to copy

### Web-cookie providers and browser capture

ExtremeRouter's browser helper launches Chromium with a debugging port and explicitly warns that any local process can read cookies for every site (`ER: src/lib/browserDebug.js:1-18`). Registry entries instruct users to paste full cookie jars (`ER: open-sse/providers/registry/qwen-web.js:27`). This creates credential-theft, account-ban, provider-change, and support risks. **Do not add web-cookie credentials, CDP attachment, browser profile inspection, cookie refresh, or web-UI protocol scraping.**

RouteNest already has a legacy `--capture` mode whose flag says it records all traffic (`RN: main.go:31-56`), and its capture record includes request/response bodies, headers, and cookies (`RN: internal/proxycore/capture.go:39-52,90-100,134-171`). That existing narrow diagnostic is not precedent for adaptation; do not expose it remotely or extend it into browser/session capture. Its retention/redaction/deprecation deserves a separate security review.

### Anti-bot bypass and TLS impersonation

ExtremeRouter's TLS client advertises Chrome JA3/JA4 impersonation specifically to pass WAF fingerprinting (`ER: open-sse/utils/tlsClient.js:1-23,95-151`). **Do not copy generic browser TLS impersonation, proof-of-work/Turnstile bypass, fake cookies, residential-proxy guidance, or WAF evasion.**

RouteNest currently contains a narrowly scoped Bun ClientHello reproduction for OpenCode Zen (`RN: internal/upstream/zen/tls.go:9-27,45-65`; `RN: internal/zen/zen_proxy.go:199-228`). This review does not endorse expanding it. Keep that exception isolated and subject it to an independent product/legal/security decision; do not generalize it to arbitrary providers.

### MITM root CA and traffic interception

ExtremeRouter can generate a root CA and dynamic leaf certificates (`ER: src/mitm/cert/rootCA.js:22-92,95-163`) and install trust roots into system stores (`ER: src/mitm/cert/install.js:83-132`). **Do not copy any root-CA generation, trust-store installation, DNS redirection, TLS interception, or privileged MITM helper.** It is incompatible with RouteNest's desired least-privilege boundary.

### Cloaking, spoofing, and provider-identity forgery

ExtremeRouter's Claude path creates spoofed client versions, fake user/device/account/session identity, renamed tools, decoy tools, and billing metadata (`ER: open-sse/utils/claudeCloaking.js:1-39,42-90,105-127,129-165`). **Do not copy identity spoofing, anti-ban cloaking, fake billing headers, fake user IDs, decoy tools, or client-version impersonation.** Protocol normalization must preserve truthful client and gateway identity.

### Semantic near-match response cache

ExtremeRouter's semantic cache serves a cached response when Jaccard token-set similarity crosses a threshold (`ER: open-sse/services/semanticCache.js:1-24,26-51,111-167`). Even with per-key partitioning, lexical similarity does not prove equivalent intent, authorization context, freshness, tools, hidden instructions, or expected nondeterminism. **Do not implement semantic near-match reuse.** If caching is ever demanded, reconsider only exact canonical request hashes with explicit opt-in, strict identity/tenant partitioning, short TTL, and no tool-bearing requests.

## Licensing and provenance

- ExtremeRouter is MIT licensed at the reviewed HEAD (`ER: LICENSE:1-21`). MIT permits reuse subject to retaining its copyright and permission notice in copies or substantial portions; this is not legal advice.
- RouteNest is also MIT licensed (`RN: LICENSE:1-22`) and already records the ExtremeRouter-derived provider registry and notice (`RN: THIRD_PARTY_NOTICES.md:15-44`).
- Prefer clean, idiomatic Go reimplementation of the narrowly selected behavior. If RTK filters, test vectors, tables, text, or other code are copied or closely translated, record the exact source path and reviewed commit `b7e896bb8f46ac3ca03783eafd9ba304a4976ac2`, preserve the MIT notice, and update `THIRD_PARTY_NOTICES.md` as needed.
- Do not copy provider logos, vendor marks, external catalog data, or third-party-derived code merely because the enclosing repository is MIT; verify each asset/data source and its notice separately.
- Licensing permission does not resolve provider terms of service, account authorization, privacy, anti-circumvention, trademark, or security concerns. Those concerns are why the avoided features remain rejected even where source code is MIT licensed.

## Final priority order

1. Fix parallel Responses tool calls, semantic HTTP-200 classification/fallback, canonical token budgets, silent media loss, and default request-body limits.
2. Add named/scoped keys and fail-closed ACL, including alias/pin/combo expansion.
3. Add per-key/global inbound rate and response-lifetime concurrency admission.
4. Add observational latency/error metrics, capability provenance/drift audit, verified proactive quota readers, and server-authoritative route simulation.
5. Add strict opt-in deterministic tool-result compression.
6. Build the scalable usage/cost read model without weakening durable budget authority.
7. Add coherent backup/restore, then attested headless/OCI distribution.
8. Add the safe local client-configuration helper.
9. Add breaker probe leases only after measured need.
10. Add one optional modality only after demonstrated demand.
11. Never pursue the explicitly rejected browser/session, anti-bot, MITM, spoofing, or semantic near-match paths.
