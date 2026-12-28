# Changelog

Notable user-facing changes are grouped by release, newest first. Beta releases are previews, not stable releases.

## [0.5.22] - 2026-12-29

### Changed

- Model Usage moves to the bottom of the admin dashboard and merges Cline account pool, login connection and Provider API-key request-log totals per model.
- Dashboard overview averages response time and time to first token from successful requests, drops impossible TTFT samples, and falls back to all samples when nothing succeeded.

### Fixed

- An unknown or unresolvable model now falls back to the configured default model and then the free alias instead of blocking the request.
- Time to first token is recorded for non-streaming responses and for streaming responses without reported usage.

## [0.5.21] - 2026-12-28

### Changed

- Client API Keys is a standalone Connections page. Its create form now lives in the page body, the key name is required, and the page shows copyable OpenAI (`/v1`) and Anthropic base URLs for the current gateway address.
- Accounts & Credentials has two tabs: one for other providers and one for Cline diagnostics and the account pool. The collapsed Cline diagnostics block is gone, and the Cline account table, pool status, token totals and model usage are fully readable.
- Models & Access lists Logical Model first and opens Logical Model by default when selected from the sidebar.
- The Providers page removes the legacy provider-family migration review UI; migration remains available through the admin migration API documented in `docs/api-configuration.md`. Provider page labels and links to Client API Keys are corrected.
- The duplicate advanced-settings shortcut hub is removed from System Settings, and Provider Health section headings now describe their scope.

### Fixed

- Dashboard, onboarding and Quick Start links open the standalone Client API Keys page.
- Provider labels and translations are consistent between Chinese and English, and the admin i18n gates parse legacy double-quoted dictionary entries as well as single-quoted entries.

## [0.5.20] - 2026-12-28

### Fixed

- Admin console readability and mobile layout: Models & Offerings metadata is at least 12px on desktop tables and mobile cards, mobile cards use compact inline metadata and load 10 offerings at a time, and buttons, links and disclosure summaries keep 40px touch targets. Security subtabs wrap on phones instead of clipping, the request-detail header wraps cleanly, sortable provider headers meet the desktop target size, and Provider Health defaults to needs-attention items when any exist.
- Page headings are now semantic (`<h1>` page titles, `<h2>` section headings). The credentials page title follows the active subtab (Accounts & Credentials or Client API Keys), and the quota empty state includes a Connect provider action.
- Language switching no longer leaks English or Chinese labels: login password placeholder and Forgot password link translate, provider auth kinds and summary labels localize, provider tabs and the managed free-route combo name localize, and About privacy text with inline code restores Chinese correctly.
- Combo saves use an optimistic revision check: an outdated revision returns HTTP 409 and the console reloads instead of overwriting a newer edit. Legacy revision 0 saves remain accepted; toggles and prune operations advance the revision.
- Deleting a provider or tombstoning a provider family clears stale family defaults and prunes pinned combo entries, including the managed free route. Joining another family cleans up the old family and reseeds defaults. Stale defaults redirect to the unique remaining family offering and are persisted.
- Disabled provider model IDs remain valid combo targets so entries can survive until the provider is re-enabled. Crash recovery prunes references to providers that were already deleted.
- Routing model-offering projections are cached per catalog generation and cloned on return; configuration, provider, family, model and removal mutations bump the generation so cached offerings stay fresh.
- Rate-limit detection recognizes `resource exhausted` variants as quota signals, keeps `limit exceeded` as a transient rate limit, and caps Cline reset windows consistently.

## [0.5.19] - 2026-12-27

### Fixed

- Generic throughput `429` responses (for example `"Too many requests. Please try again later."`) now retry the same provider up to two times with 1s/2s backoff instead of immediately disabling the route for minutes. If retries are exhausted, only a short 5-second cooldown is applied; long `Retry-After` values are capped.
- Quota/free-usage `429` responses still skip the provider immediately without replaying the same provider, and honor quota reset/retry windows.
- A successful retry or provider/model Test now clears stale transient cooldown state.
- Provider-family resolution errors now report the real blocker (such as `cooling down until ...`) instead of claiming a model has no enabled route.
- Same-provider retry behavior applies in both legacy and enforce dispatch paths.

## [0.5.18] - 2026-12-27

### Fixed

- Legacy unpinned combo entries keep model-level routing across enabled provider families instead of being re-pinned to a stale default family; explicit `providerFamilyId` entries remain isolated to their family.
- Enforce mode skips invalid or unavailable combo entries and continues to later configured entries, matching legacy mode. Remaining family-pinned entries fall through after 400/401/403/422 rejections.
- Chat and Responses streaming combos can retry through every configured entry, and legacy retries advance to the next entry instead of restarting from entry 1.
- Exhausted combo errors name the requested combo instead of leaking internal provider/model IDs in both dispatch paths. Context-length errors keep their truncate-and-retry behavior and operator stop rules still halt.
- Removing a model prunes family-pinned combo entries only when no instance in that family still offers the model, both in server cleanup and the console's draft reconciliation.

## [0.5.17] - 2026-12-25

### Fixed

- A combo entry pinned to a provider family no longer aborts the combo when its provider answers with 400/401/403/422; the next configured entry is tried instead, in both the legacy and enforce dispatch paths.
- When every combo entry fails, the error names the requested combo (`combo "<id>" has no available entry (N tried)`) instead of leaking internal provider-family and model IDs.

### Tooling

- `RELEASE_NOTES.md` now uses `{{VERSION}}` for filenames and download commands, substituted from the release tag by the release workflow; a leftover placeholder fails the release.

## [0.5.16] - 2026-12-25

### Fixed

- The Providers auth cell no longer splits Chinese labels mid-word (`公共身份` renders on one line, breaking at the separator instead).
- Every onboarding checklist step now shows the same Complete/Pending text label, so completed state is not communicated by colour alone.
- The Health diagnostics model input placeholder no longer clips in English.

### Tooling

- `tools/ui_inventory.js` now authenticates against a disposable instance and adds a multi-viewport, light/dark layout audit (`VIEWPORTS`, `THEMES`) covering document overflow, element overflow, clipped text and off-viewport dialogs.

## [0.5.8] - 2026-12-22

### Fixed

- Automatic context compaction requires explicit opt-in. Turning it off also prevents emergency truncation and Anthropic history edits. Full contexts return a client-readable `context_length_exceeded` error. Context Saver remains a separate, optional setting.
- Model discovery exposes reasoning levels for known models and provider declarations. Each routing attempt translates the requested setting using its own offering. Request Logs show the requested and forwarded settings, including thinking budgets and the upstream model ID.
- Responses preserves shorthand messages, multipart text results, parallel function calls and continuation IDs on native Responses routes. Streamed summaries, messages and tool calls have distinct output items and appear in the completed response.
- Generated tool and Responses item IDs remain distinct when parallel calls start in the same clock tick on Windows. The v0.5.7 build failed this check and was never published.
- Models & Offerings opens on Model Catalog. Provider changes refresh both views, and providers that share a model ID appear in their own groups.

## [0.5.6] - 2026-12-18

### Fixed

- Native thinking controls now reach the upstream on every protocol. A request's reasoning effort (`reasoning.effort` or `reasoning_effort`) is normalised once and mapped to native thinking settings for OpenAI Responses (`reasoning.effort` plus `include: ["reasoning.encrypted_content"]`), Anthropic Messages (`thinking` with an effort-scaled `budget_tokens`, including the explicit disabled state) and Gemini (`thinkingConfig` budget with `includeThoughts`). `"none"`/`"off"` disables thinking instead of being forwarded as an effort string.
- `/v1/responses` keeps the thinking-related request fields it previously dropped: `include`, `previous_response_id` and the reasoning effort, so clients that ask for encrypted reasoning or follow-up turns get them.
- Reasoning reaches clients on every protocol. `/v1/responses` streams reasoning as a proper reasoning output item (`response.output_item.added` / `response.reasoning_summary_text.delta` / `...done`) and returns it as a reasoning item in non-streamed responses; Responses input reasoning items are mapped back to assistant `reasoning_content` on translated calls; Gemini `thought` parts are returned as reasoning content instead of being lost.

## [0.5.5] - 2026-12-18

### Added

- WorkBuddy global providers fetch the account's own **CLI model catalogue** from `GET https://www.workbuddy.ai/v3/config` during model sync and import previews. The catalogue is the contract the service checks; the static preset list is only a fallback.
- WorkBuddy logins now resolve the account object from `/v2/plugin/login/account` and persist the uid, enterprise id, department and domain. Chat requests send the WorkBuddy identity headers (`X-User-Id`, `X-Enterprise-Id`, `X-Domain`, `X-Agent-Purpose`, WorkBuddy user agent, origin/referer), or the explicit `X-No-*` markers when an older connection has no account profile.
- Provider call logs name the credential mode (`mode=oauth` or `mode=api_key`) and the bound connection count, so "connected account" versus "request used an API key" is visible.

### Changed

- The WorkBuddy preset now lists the current global CLI model IDs instead of the domestic CodeBuddy IDs. Existing providers should refresh with **Select Models** (or **Sync all**) and remove stale entries; the old IDs are not served by the global account catalogue.
- A failed WorkBuddy probe for `service info not found` now says the model is absent from the account catalogue and points at **Select Models**.

## [0.5.4] - 2026-12-17

### Fixed

- WorkBuddy and CodeBuddy chat requests no longer fail with `dial tcp 0.0.0.1:443: connection refused` on networks where the CDN returns only the `0.0.0.1` sinkhole and an unreachable NAT64 address **and the host's CNAME is itself**. The previous rescue only followed a non-self CNAME, so `www.workbuddy.ai` was returned unchanged while the apex `workbuddy.ai` and `www.workbuddy.ai.eo.dnse2.com` resolved. The dialer now tries the EdgeOne zone alias and the apex domain when every direct answer is unusable.
- Provider egress overrides set to direct now use the same sinkhole-aware dialer instead of a plain `net.Dialer`, so a per-provider direct egress cannot reintroduce the failure. IPv4-mapped 16-byte answers are also checked in their 4-byte form.

## [0.5.3] - 2026-12-17

### Added

- A global **Model scope** switch in the top bar (and on the Routing page) with three states: all models, free only and paid only. It filters the client `/models` list, limits which models requests may use, and keeps the legacy `onlyFree` flag in sync for older readers.
- An **Endpoint type** selector when adding or editing a provider: OpenAI Chat Completions (default), OpenAI Responses, Anthropic Messages and Google Gemini. RouteNest translates its OpenAI-shaped requests to the selected protocol, converts the upstream answer back to OpenAI format (including a synthesised chat SSE stream), uses protocol-appropriate auth headers and paths, and discovers models from Anthropic and Gemini catalogues natively.

### Fixed

- A request naming a disabled model, a model outside the current scope, or a paid OpenCode model that RouteNest does not proxy now falls back to the first eligible model in the fallback chain (including the built-in free chain) instead of failing with a 400. The request log records the originally requested model. A clear error remains only when no fallback exists.
- Provider-scoped free offerings are considered before an ingress scope rejection, so an enabled provider that declares a model free still serves it under free-only scope.
- Combos skip paid OpenCode entries as temporarily unavailable and continue with the next entry instead of aborting.

## [0.5.2] - 2026-12-16

### Fixed

- Device-code logins and other upstream requests no longer fail with "connection refused" on networks where a CDN (Tencent EdgeOne for WorkBuddy and CodeBuddy) answers DNS with `0.0.0.1` and WSL adds an unreachable NAT64 address. The shared outbound transport now drops unroutable addresses, prefers reachable IPv4, and falls back to the domain's CDN-edge alias when every direct answer is unusable. Ordinary DNS failures keep their original behavior.

## [0.5.1] - 2026-12-16

### Changed

- Provider credentials are split into two explicit cards in a "Connection and credentials" section: API Key and OAuth. The OAuth login panel and account picker live inside the OAuth card and disappear in API-key mode; the API key field disappears in OAuth mode.
- The declared catalogues for WorkBuddy, CodeBuddy Intl and CodeBuddy CN now match the reference registry (19, 18 and 17 models) instead of the handful of seeded IDs.
- Creating a provider from a declared-catalogue preset seeds that catalogue, so a connected OAuth account is routable immediately after saving.

### Fixed

- A connected account now matches its saved provider by definition and host, not only by exact base URL. Providers whose stored URL includes `/chat/completions` no longer show "Models not discovered" and "Configure provider" while the provider actually exists.
- "Test connectivity" on a saved provider probes up to four declared models and reports the first success, instead of failing when the first model is gated for that account (for example WorkBuddy's `hy3`).
- Opening an OAuth provider from the table now loads the preset catalogue first, so the account picker only offers accounts for that service; before, every service's accounts could appear together. The OAuth card also keeps the connect/re-login actions available when editing an existing provider.
- Desktop UI pass: account checkboxes no longer stretch across the row, the duplicated credential-mode hint is gone, the pending-model badge fits its column, completed setup steps render a check icon instead of a missing-glyph box, the provider table headers have room, and the egress-proxy hint spans the page instead of a narrow column.
- The model picker, provider tile and editor agree on the provider after a base-URL edit, so "Manage models" opens the existing provider.
- The public provider directory is regenerated from the corrected catalogues.

## [0.5.0] - 2026-12-15

### Added

- An explicit authentication mode in the shared provider editor: API key or OAuth. Login presets can be configured with an API key when the upstream supports one, API presets cannot bind OAuth accounts, and switching modes no longer mixes credentials.
- One-click "Configure provider" from a connected account card, pre-selecting the provider, definition and account without saving or importing automatically.
- Service-scoped account picker: only accounts matching the provider definition's auth flow are offered, mismatched legacy selections are pruned with a hint, and providers without an account remain saved and editable.
- Provider setup search now matches names, notes, base URLs, hosts, auth flow and category, including `free`, `oauth`, `custom` and `local service` queries, and the catalogue keeps every preset searchable while it loads.

### Changed

- Providers now persist `authType` and `definitionId`. Existing configurations migrate in memory on load and are written in the new shape on the next save; no manual state edits are required.
- Runtime resolution is definition-first (adapter, protocol, declared catalogue, model namespace), so base-URL drift no longer breaks model resolution for OAuth providers with declared catalogues.
- Declared-catalogue rechecks restore previously delisted models and clear miss counters instead of permanently delisting them.
- Save, preview and discovery now reject accounts whose service does not match the provider definition, preventing tokens from being sent to the wrong upstream.
- OAuth providers always require credential-backed dispatch; a provider without a bound account is excluded from routing rather than failing mid-request.

### Fixed

- WorkBuddy, CodeBuddy, GitHub and other OAuth providers with declared catalogues now resolve their models after connecting, including after editing the base URL.
- Deleting the last account of an OAuth provider no longer locks the editor; the provider is saved as unconfigured until an account is bound or the mode is switched.
- Switching a provider to API key mode and back to OAuth no longer clears the login panel.
- Legacy singular `connectionId` state is normalized into `connectionIds` in memory and on save.
- Automatic compaction disabled by the administrator is now honoured by every emergency truncation path (single-model retries, combos and Anthropic streams); the upstream context error is returned instead of silently rewriting history.
- Provider model preview applies the selected account and definition overrides for saved providers.
- Provider setup search no longer freezes after a catalogue load error.

## [0.4.0] - 2026-12-10

### Added

- Server-backed gateway diagnostics in the admin console for inspecting runtime health and configuration.
- Server-authoritative live routing preview showing which account, combo and fallback a request would select before dispatch.
- One-click Claude Code client setup from the desktop app: generate and apply the client configuration without manual file editing.
- Optional display names for client API keys, plus clearer provider reliability signals and model capability evidence in the admin console.
- Website additions: provider directory, client integrations and first-request walkthrough, troubleshooting guide, API matrix, and improved quick-install documentation.

### Changed

- The context-savings trigger is now an estimated request-token threshold with 32K–1M presets instead of a byte count. Legacy `minBytes` configurations migrate to `minTokens` (`bytes / 4`), and Request Logs show the estimated input tokens alongside the savings.

### Fixed

- Connecting an existing OAuth provider now yields usable models instead of an empty offering set.
- Gateway Diagnostics English translations are complete.
- Operational admin pages are organized consistently and bilingual labels repaired across the console.
- Website copy no longer mixes languages and release details hydrate correctly.

## [0.3.0] - 2026-12-02

### Added

- Official headless Linux builds for `amd64` and `arm64`: raw static executables plus Debian/Ubuntu `.deb` packages and an x86_64 Fedora/RHEL `.rpm`. They run without GTK, WebKit, Wails, Node.js or a graphical session.
- A hardened systemd unit with a restricted `routenest` service account, private `/var/lib/routenest` state, loopback-only listening and data-preserving install/upgrade/removal behavior.
- `routenest auth setup` for confirmed-fresh headless installations. It initializes the empty client-key store, prints one installation-specific bootstrap secret to a local terminal, and writes only its verifier. It refuses established, prepared, corrupt or uncertain state.
- Release-aware download metadata on the website: headless and package entries activate only when the matching asset exists in the latest stable release.

### Changed

- Desktop archives now contain only the executable, `LICENSE` and `THIRD_PARTY_NOTICES.md`; the bundled README, changelog and installation instructions are removed.
- The release workflow cross-builds headless Linux targets, produces Debian and RPM packages, normalizes their SPDX SBOMs, and retains exact asset inventory validation, checksums and attestations.
- The website documentation page is now an index of authoritative repository guides rather than duplicate copies of their content.

## [0.2.0] - 2026-12-02

### Added

- Optional context savings before dispatch: an in-process Go compressor for `git diff`, `git status`, `git log`, `grep`, `find`, `ls`, `tree`, line-numbered file reads and build output. It is off by default, preserves error results, never grows or empties output, and needs no sidecar.
- Per-request context-savings receipts in Request Logs (engine, bytes before and after, estimated tokens saved, compressed messages, filters) and a `X-RouteNest-Context-Saver: off` bypass.
- Optional external Headroom engine for deployments that want heavier JSON, AST and model-based compression. The built-in engine remains the default.
- A dedicated Context savings card and clearer grouped layout on the Runtime Tuning page.

### Fixed

- Automatic context compaction now avoids orphaning tool results at the retained-tail boundary and after truncation.
- The Anthropic context-management polyfill now sends a system summary instead of an Anthropic-only compaction block to OpenAI-shaped upstreams, clamps the compaction trigger to the real model window, and no longer drops `instructions`.
- Compaction summary generation resolves combo names to real entry models and records the combo's narrowest context for truncation budgets.
- The OpenCode settings UI now exposes and preserves the summary model instead of clearing it on every save.

## [0.1.0-beta.1] - 2026-11-14

**RouteNest v0.1.0-beta.1 - First public preview.** This is the first public prerelease for evaluation; APIs and state formats may change during the beta.

### Added

- A self-hosted AI gateway with OpenAI Chat Completions, a chat-completions-backed subset of OpenAI Responses, and Anthropic Messages, including streaming, tools, reasoning content and usage where supported by the upstream.
- Account rotation, per-model cooldowns, ordered routing combos, a global fallback chain, aliases, optional session affinity and a read-only Route check.
- 111 built-in provider definitions, including 109 selectable presets, custom OpenAI-compatible endpoints and local model runtimes. Model discovery supports approval of newly found models and provider-scoped offering management.
- Provider limits, usage and quota views, request-attempt logs, a default egress proxy pool, per-provider overrides and a separate OpenCode Zen pool.
- An embedded English/Chinese admin console with light/dark themes and client setup examples; CLI/server and Docker deployment from source.
- Versioned desktop archives for Windows x64 (`routenest_0.1.0-beta.1_windows_amd64.zip`), macOS Apple Silicon (`routenest_0.1.0-beta.1_darwin_arm64.tar.gz`) and Linux x64 (`routenest_0.1.0-beta.1_linux_amd64.tar.gz`). Each extracts to a folder of the same base name containing `routenest-desktop.exe` (Windows) or `routenest-desktop` (macOS/Linux), `LICENSE`, `THIRD_PARTY_NOTICES.md` and release instructions as `README.md`.
- Three matching SPDX SBOMs (`routenest_0.1.0-beta.1_windows_amd64.spdx.json`, `routenest_0.1.0-beta.1_darwin_arm64.spdx.json`, `routenest_0.1.0-beta.1_linux_amd64.spdx.json`), `SHA256SUMS` covering the six archive/SBOM files, and GitHub build/SBOM attestations. SBOMs inventory components; they are not vulnerability-free certification.

### Changed

- Updated the release toolchain to Go 1.26.11 and upgraded SAML, JOSE and Echo dependencies to current patched releases.

### Security

- One-time administrator setup with no default password, Argon2id password hashing, durable revocable sessions, server-side roles, session-bound CSRF, OIDC/SAML sign-in and a security audit journal.
- Single-use administrator recovery codes and explicitly enrolled, revocable desktop trust using Windows Credential Manager, macOS Keychain or Linux Secret Service. Unavailable protected storage falls back to password sign-in, not plaintext device credentials.
- Loopback listeners by default; hosted administration requires an exact canonical URL, trusted-proxy configuration and operator-provided HTTPS termination.
- Client-key changes are published after durable persistence. Unavailable or uncertain authentication storage fails closed; a validated, intentionally empty key list still permits anonymous model/inference access for compatibility.
- Account-only deletion preserves client keys and unrelated gateway configuration. Windows private paths use protected current-user/SYSTEM ACLs; replacement uses Go's directory-rooted rename, not a claimed write-through move.

### Preview limitations

- Windows artifacts are unsigned; macOS artifacts are not Developer ID-signed or notarized. There is no Intel macOS artifact, installer, separate CLI release asset or published container image in this preview.
- Desktop users need the platform WebView runtime: WebView2 on Windows, system WKWebView on macOS, and GTK 3 plus WebKitGTK 4.0 on a compatible glibc-based Linux desktop. WebKitGTK 4.1 alone does not satisfy the Linux artifact. Go and Node.js are not required to run these downloads; source builds use Go 1.26.11 or newer.
- Presets are configuration templates, not integration certification. API translation is incomplete, Responses features must be expressible as chat completions, non-text protocol translation is unsupported, and token counts are local estimates.
- Upstream availability, pricing, authentication, entitlements and terms remain the user's responsibility. Free-first/free-only classifications are not zero-cost guarantees; the Cline account integration is unofficial.
- Provider credentials, refresh tokens and generated client API keys remain plaintext in the data directory, protected by filesystem permissions rather than encryption at rest. Secure the directory and its backups.
- CI is configured for automated Go, race, frontend, localization, Docker and browser checks, native builds, windowless readiness self-checks, archive/SBOM/manifest validation and attestations before creating a reviewable prerelease draft. Desktop simulations and compilation do not certify packaged WebViews, real OS credential stores, clean-system installation, signed upgrades or every live provider. Consult tagged workflow results for pass/fail evidence; a draft is not publication or proof of immutability.
- The built-in update check follows stable releases only; download previews explicitly from the tagged release page.

### Upgrade guidance

- Stop all RouteNest processes and back up the entire selected data directory before replacing a development build or beta. Keep the account pool and `.routenest-accounts.json.initialized` together, and keep the administrator snapshot and journal together; protect referenced SSO secrets and save the recovery code separately.
- Verify the archive and SBOM against `SHA256SUMS`, and verify GitHub build attestations for those files and the manifest before extraction. For an immutable published release, also use `gh release verify v0.1.0-beta.1 --repo dhananjaym182/RouteNest` and `gh release verify-asset v0.1.0-beta.1 <downloaded-asset> --repo dhananjaym182/RouteNest` to verify the signed release/asset binding. These are separate from build provenance. Reuse the same data directory and OS user; first-run controls are never resets.
- Older binaries may reject newer administrator metadata. Roll back with the old executable and a complete compatible backup, not by deleting identity files or mixing snapshot/journal versions. OS-vault desktop trust is not part of a portable directory backup.

See [release notes](RELEASE_NOTES.md) for installation and verification commands and [data and upgrades](README.md#data-and-upgrades) for backup details.

[0.5.8]: https://github.com/dhananjaym182/RouteNest/releases/tag/v0.5.8
[0.5.6]: https://github.com/dhananjaym182/RouteNest/releases/tag/v0.5.6
[0.5.5]: https://github.com/dhananjaym182/RouteNest/releases/tag/v0.5.5
[0.4.0]: https://github.com/dhananjaym182/RouteNest/releases/tag/v0.4.0
[0.3.0]: https://github.com/dhananjaym182/RouteNest/releases/tag/v0.3.0
[0.2.0]: https://github.com/dhananjaym182/RouteNest/releases/tag/v0.2.0
[0.1.0-beta.1]: https://github.com/dhananjaym182/RouteNest/releases/tag/v0.1.0-beta.1
