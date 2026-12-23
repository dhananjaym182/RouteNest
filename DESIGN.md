# Design

## Source of truth

Active, reconciled 2026-11-08. This document owns current UI design and interaction rules. [CONTRACTS.md](CONTRACTS.md) records the Phase 1 cross-cutting authority proposal, canonical navigation baseline, current permissions, destructive-operation proposals and model-mutation identity for review. [CONTEXT.md](CONTEXT.md) owns domain vocabulary. Accepted ADRs own hard-to-reverse architecture and persistence decisions. Until the reconciliation proposal is accepted, accepted ADRs and server-enforced security policy remain authoritative within their scopes; current code is implementation evidence, not automatic product intent.

## Brand

Approachable, clear developer application. Real configuration and honest status build trust. Avoid decorative heroes, tiny metadata, unnecessary jargon and dense capability dashboards.

## Product goals

One Connect provider entry point on Providers; original integrations and request contracts preserved. Generic provider OAuth creates a Provider Connection that is selected before explicit provider save. Native Cline OAuth directly creates a Cline Account and is protected from deletion; native OpenCode Zen uses its existing configuration flow. Providers presents one instance inventory with provider-scoped Test, Edit and Refresh actions. Models leads with primary provider-specific offerings and keeps the logical catalog as a secondary, explicitly ID-wide view.

## Personas and jobs

Self-hosted gateway operators connect services, add accounts, choose models and diagnose issues. New users need clear choices; experienced operators retain advanced controls.

## Information architecture

Keep all 15 primary canonical sidebar routes, the dedicated Client API Keys destination (`#client-keys`), and all four compatibility aliases recorded in `CONTRACTS.md`. Each sidebar destination maps to one deterministic panel and section; `/admin/#credentials` always opens Provider Credentials, while Client API Keys remains its own sidebar destination. Providers owns shared setup and connected instance inventory. Accounts & Credentials owns one unified upstream inventory of native Cline OAuth, provider OAuth/token connections and API credentials (with Cline pool diagnostics in a disclosure rather than a separate Cline tab), plus the inbound client-key view; provider secrets remain edited through their provider owner. Providers has instance inventory and OAuth directory tabs; native service configuration, proxies and headers live with each provider. Network owns the shared default egress pool plus the current read-only named global/Zen egress projection; custom-provider override editing remains under Providers because no generic binding projection exists. Models leads with provider-specific Model Offerings and keeps the ID-wide logical catalog plus provider-family defaults in secondary disclosures/views. Settings, Updates, and About are dedicated pages rather than nested tabs: Settings owns persisted theme/language and model-scope controls plus shortcuts; Updates owns stable-release checks and release information; About owns product, build, link, and privacy information. Compatibility aliases remain supported but are not duplicate sidebar destinations.

Overview is state-aware. A configured returning installation keeps the metrics dashboard;
an authenticated installation without a completed first request shows the backend-owned
setup checklist inside the same canonical `#dashboard` route. It reuses Provider, Models,
API Keys and Quick Start owners rather than duplicating their forms. Security state and
provider verification come from backend stores; browser storage may only remember a
temporary presentation preference to view metrics.

## Design principles

One primary action; progressive disclosure; reuse working forms and handlers. Enabled means configured, not tested healthy. Do not invent model access, auth flows or status.

## Visual language

The primary shell is a 248px sidebar (64px collapsed rail) with a slim vertical edge handle, a 64px top action bar, and clamped page gutters. On small screens the duplicated shell page title yields to the page's own header so the compact action controls fit without truncation; the drawer keeps theme, language and sign-out controls. Cards and inputs share the compact radius/control rhythm; primary actions are flat rather than glowing. Status marks, carets and check/cross feedback use inline SVG or CSS shapes, never dingbat glyphs missing from the embedded font subsets.

Inter and the existing CJK/system fallbacks own normal app content and metrics. Machine-readable values use the shared monospace token where the existing component marks them as technical; setup-form controls retain the current UI-font exception. The current approved baseline does not rely on an active bundled monospace face; any reconsideration is unresolved in `CONTRACTS.md`. The IBM declarations sit inside an unclosed historical CSS comment, so documentation and verification must not claim that IBM Plex Mono is loaded until a separately approved font change activates matching `@font-face` rules. Preserve the intentional dark/light themes, 14px body, 26-28px desktop page headings, 25px mobile page headings, 17-19px section headings, and shared spacing and border tokens. Existing dense table metadata may remain 11-12.5px only when contrast, zoom and full-value access pass the acceptance matrix.

## Components

Reuse shared drawers, confirmations, original provider editor, provider-login/import modals, buttons, inputs, selects, tables, cards and model controls. Preserve the existing primary, neutral, danger and compact variants, labelled form/error patterns, real table headers and responsive compact/card projections. Add a searchable setup directory; temporarily move original Cline/OpenCode nodes from Providers into its workspace and restore them without cloning IDs/listeners. Existing CSS tokens own spacing, sizing, radii, borders, typography, focus and state styling; do not create a parallel design system.

Administrator sign-in and password recovery are plain full-page views under `/admin/`,
with `#login` and `#recover` navigation, a shared wordmark/preferences header, one main
landmark, and top-aligned forms. They are not modal dialogs and do not trap focus.
Avoid decorative badges, floating cards, shadows, gradients, blurred backdrops, and
animated controls on these pages. Normal document scrolling keeps forms usable on
small screens and at enlarged text/zoom. Recovery results remain visible until the
replacement code is acknowledged and the user selects Finish; browser history must
not replay recovery or carry password, recovery-code, or session values.

## Accessibility

Use semantic labelled dialogs and buttons, keyboard-operable tabs/sorts/rows/dropdowns, topmost-surface focus containment, deterministic focus restoration, Escape dismissal, meaningful state text and reduced motion. Preserve provider authentication dialogs and mobile navigation behavior. Administrator login/recovery pages use document focus order; Escape does not dismiss them. Visible focus and state meaning cannot rely on color alone; future browser gates use WCAG 2.2 AA contrast and focus criteria. Unauthorized, unavailable, unknown, unsupported, disabled and zero are distinct states; the proposed detailed role/state acceptance requirements are recorded in `CONTRACTS.md` for review.

## Responsive behavior

Verify 1440, 1280, 1024, 768, 390 and 360px in both themes, with representative English and Chinese checks at desktop and mobile widths. No document-level horizontal overflow is allowed. Intentionally wide tables scroll inside their component or use the existing compact/card form. Provider, credential, model-offering and routing-combo inventories use container-driven card projections once their available inline width would compress columns or actions: provider cards below 1000px of content width, credential cards below 1040px, model-offering cards below 1000px and routing-combo cards below 820px. Desktop management tables keep every action on one line and wrap long names instead of clipping them; compact cards let action rows wrap within the card and use two columns when the container permits. Provider items and filters stack or pair on mobile; drawers fit the viewport and scroll internally. Preserve the existing off-canvas navigation behavior up to 900px; proposed coarse-pointer, 200% zoom and detailed verification criteria are recorded in `CONTRACTS.md` for review.

## Interaction states

Loading, empty, retry, error and success states are explicit and remain inside their owning labelled component; a failed/forbidden read is never presented as zero or empty. No authentication or saves occur until deliberate action. Retain existing auth polling/errors, config autosave, explicit provider save and reviewed model import. Busy mutations suppress duplicate submission, preserve recoverable input on failure and announce completion once. Guard stale async auth results and dirty editor state. `CONTRACTS.md` records proposed navigation, refresh, draft-preservation and confirmation acceptance rules; destructive confirmations must identify exact resource scope and never expose secrets.

## Content voice

Short user actions: Connect provider, Sign in, API key, Models, Advanced settings. Explain next steps, not compatibility stores. Preserve English/Chinese translations.

## Implementation constraints

Go-embedded vanilla HTML/CSS/JS and existing manifests. UI refinement under this design adds no dependencies, new endpoints, storage migrations or backend/adapter rewrite. `internal/admin/ui/css/102_console_polish.css` is the final cascade layer for compact shell chrome, responsive inventory cards, touch spacing and typography rhythm; it reuses the existing tokens and leaves behavioral owners unchanged. AuthFlow comes from backend metadata, never preset key inference. Generic provider OAuth creates a connection selected before explicit provider save; Cline OAuth creates a Cline Account directly. Native Cline individual and bulk credential deletion are protected in the admin UI and API. Independent model connectivity testing targets an explicit provider instance when supplied and does not require a bare-model routing-family default; routing and combo resolution retain strict family validation. OpenCode has no supported OAuth/session import admin endpoint. Preserve existing dirty edits. C1 account deletion is implemented as the isolated Phase 2 safety fix recorded in `CONTRACTS.md`; C2 provider-scoped model removal remains a separate proposed backend fix, not a UI change authorized by this document.

Settings controls shown to operators must persist and affect the stated behavior: appearance language and theme are local preferences, model scope posts to the server configuration owner, and settings never invent non-functional controls. External links follow native anchor navigation in ordinary browsers and use the backend OS-browser helper only in the native desktop shell; success feedback is shown only after the helper actually starts the opener.

Desktop first-run administrator creation and trusted-device credential access belong to
the embedded Wails origin and its native binding. The localhost admin UI owns browser
login, credential-backed password recovery, trusted-device management and the state-aware
Welcome page, but it does not gain an anonymous setup or native credential authority.
Recovery codes are shown once; only recovery and desktop-device verifiers are durable.

## Open questions

Future global defaults are deferred at the user request. The existing shared egress pool covers Cline, OAuth and custom providers without overrides; native Zen retains its independent pool. OpenCode session-management expansion requires a separate backend/API task.
