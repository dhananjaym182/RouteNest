# Provider-family model identity and configuration design

**Status:** Approved for implementation planning on 2026-12-22.

## Goal

Keep the same upstream model independently selectable through different provider
families, while pooling accounts and instances belonging to one family under one
stable client-facing model identity. Make provider setup, the model catalog, and
routing combos show and preserve that distinction end to end.

For example, if OpenCode Zen and OpenRouter both expose
`deepseek-v4.1-flash`, clients can select `op/deepseek-v4.1-flash` or
`or/deepseek-v4.1-flash`. The first may route through eligible Zen accounts;
the second may route through eligible OpenRouter instances and their accounts.
They are separate offerings even though their upstream model strings match.
An unqualified `deepseek-v4.1-flash` uses one explicitly configured default
family for that raw model; it does not try another family on failure.

## Current behavior and root cause

The repository already has provider-instance-scoped route state, but it does not
have a provider-family model identity:

- `providers.SyncModels` projects custom provider declarations into the legacy
  model pool by raw model ID. A shared model ID can therefore have one pool row.
- The primary Model Catalog's `mergeModelsById` groups rows by that raw ID and
  displays provider aliases as secondary actions. The separate offerings view
  has instance-level rows.
- `ProviderModelPrefixes` reserves namespace prefixes against provider instance
  IDs. A new namespace resolves to one instance, and duplicate provider names
  receive disambiguating suffixes.
- `ResolveModelReference` returns an instance pin for a qualified ID. Direct
  request dispatch then pins that exact instance.
- An unqualified raw request currently tries custom provider routes and the
  Cline pool, may walk the configured global model chain, and can reach the
  `free` chain plus Zen↔Cline failover.
- Combo catalog entries carry a raw model ID plus source and provider-instance
  fields. Selection and combo execution retain an exact instance pin.
- Provider setup already pools multiple connections under one saved provider
  instance. Separate provider records, including records for the same provider
  family, are treated as different model identities.

These behaviors explain why identical raw IDs look merged in the main catalog
and why a qualified name cannot mean “any eligible account/instance from this
provider family.” Existing tests pass because they currently verify
instance-scoped qualified identities.

## Identity model

Keep three distinct layers:

1. **Provider family** is the immutable service/routing identity used for
   client model aliases and provider selection. Built-in integrations use their
   stable provider definition ID; native Cline and OpenCode Zen retain fixed
   built-in family IDs. An unregistered custom integration receives a generated
   immutable family ID by default. A configured instance can join an existing
   family only through an explicit operator choice. Similar names or matching
   model IDs never merge custom families automatically.
2. **Configured provider instance** is one endpoint and authentication pool
   attached to a family. It keeps instance-specific endpoint, provider priority
   and weight, model map, access state, price evidence, capabilities, cooldown,
   and availability. Multiple instances may be grouped under a family without
   collapsing their route-specific state.
3. **Account** is one credential or connection (including an API-key
   credential, OAuth connection, or native account). It belongs to one provider
   instance and retains its own eligibility, cooldown, usage, and rotation
   state. A provider instance may pool several accounts.

The user-selectable provider offering is keyed by **provider family + raw model
ID**. Its route projection retains all supporting provider instances and account
candidates. An identical model ID in another family produces a separate
offering. Metadata is not copied across families. If instances within one family
disagree on access or capability data, the UI shows the per-instance evidence
and a non-misleading “varies” family summary rather than inventing a merged
value.

The implementation should keep these data shapes distinct rather than
overloading the existing provider-instance ID:

- `ProviderFamily`: immutable family ID, stable definition ID when applicable,
  display name, reserved model prefix, and creation metadata.
- `CustomProvider` / `ProviderInstance`: existing instance ID plus immutable
  `FamilyID`; endpoint, auth mode, provider priority/weight, model declarations,
  and `ConnectionIDs` remain instance-owned.
- **Account/credential**: existing account or connection ID and its status,
  expiry, cooldown, and usage; provider instances reference accounts rather than
  copying account identity into the family.
- `ModelOffering`: keep the existing `(ProviderInstanceID, raw ModelID)` route
  identity and per-instance upstream model ID, cost/access, capability,
  availability, quota, and cooldown state.
- `ProviderFamilyOffering`: a new read/selection projection keyed by
  `(ProviderFamilyID, raw ModelID)`, containing its family-qualified client ID
  plus the eligible or unavailable instance-level offerings beneath it.
- Routing candidate: retains all three identifiers—family, instance, and
  credential/account—along with the family/model request alias and actual
  upstream model ID.

Add one durable `.routenest-provider-families.json` state store as the source of
truth for immutable family records, configured-instance membership, reserved
family prefixes, the per-model default-family map, and migration journal/report.
Keep existing `ProviderModelPrefixes` in `.routenest-config.json` as the legacy
exact-instance namespace map. Provider aliases and combos remain in their
existing configuration store. Family-registry IDs are immutable; renames update
only family display labels. The family-state store has a versioned schema,
atomic save, defensive snapshots, and startup reconciliation with existing
provider records.

Each family has one stable generated namespace. Known examples are `op/` for
OpenCode Zen and `or/` for OpenRouter. Custom family prefixes are generated
from the family label only as a presentation choice; the persisted prefix
always maps to the immutable family ID. Prefix reservations survive label
rename, disable, and delete. Existing exact instance prefixes remain available
as compatibility references where they are not the canonical family prefix.

Unqualified raw model routing uses an explicit per-model default-family map:
`rawModelID -> ProviderFamilyID`. This permits different model IDs to default
to different families while guaranteeing that each raw request has at most one
family. A family default is not an account choice: existing instance and
account preferences select an eligible route within that family. A qualified
alias bypasses this default map and strictly pins its own family.

## End-to-end flow

### Connect and discover

- Resolve a known provider's family from its stable provider definition, not
  account ID, display-name variation, or endpoint drift.
- Generate a fresh immutable family ID for a new unregistered custom family.
  If the operator intends another custom endpoint to be the same family, require
  an explicit “join existing family” selection. Persist the chosen family ID on
  the configured instance. Never infer custom-family equality from a name.
- Keep discovered/upstream model IDs unprefixed in provider model declarations
  and model maps. Generate the family-qualified client name as a projection; do
  not send the prefix upstream.
- Connections and multiple saved instances in the same family are grouped into
  one selectable family offering. Discovery from one account must not create a
  duplicate family identity.
- Show the generated prefix in Connect Provider before save. Preserve explicit
  model import review and provider save; do not silently activate newly
  discovered models.

### Model Catalog and public model listing

- Make provider-family offerings the primary Catalog rows. `op/model` and
  `or/model` must never collapse into one provider-specific row.
- Expand a family row to show each configured instance/account pool, whether it
  currently has eligible credentials, its upstream model mapping, and the
  access/price/capability evidence used for routing.
- Search and filters operate on both the family-qualified ID and raw model ID.
  Provider-family selection and offering-level changes must identify their
  scope; unrelated families must not inherit enablement, cost, context,
  capability, or delisting changes.
- `/v1/models` advertises one qualified model ID per active family offering.
  The unqualified raw ID stays available only when its explicit default-family
  mapping is valid. It is not a cross-family selector and is not presented as a
  merged provider offering in the admin catalog.

### Direct routing and aliases

- A family-qualified name resolves to the raw model ID plus a provider-family
  pin. An unqualified raw ID resolves through its configured default family;
  if no default exists or that family no longer offers the model, return a
  clear unavailable/configuration error.
- Candidate planning filters to active instances in that family that declare
  the model and have eligible credentials. Existing provider priority,
  strategy, model map, credential rotation, cooldown, quota, and egress rules
  still select among those candidates.
- A qualified family pin is strict: if no eligible route exists in that
  family, return an unavailable result. Never fall through to another family.
- An unqualified raw request also remains inside its single designated default
  family. Account and instance rotation may continue within that family; after
  its eligible routes are exhausted, return an error rather than switching
  families.
- The global model fallback chain may retry another model only through the
  original request's default family. A chain entry that would select a
  different family is not attempted; migration reports it as a candidate for a
  named Routing Combo.
- Audit all prior implicit cross-family paths, including global model fallback,
  `free`/Zen↔Cline failover, and automatic provider-to-Cline fallback. New
  cross-family fallback is available only through an explicitly ordered
  Routing Combo. Same-family model/account retries may continue under their
  existing limits.
- Treat the legacy `free` alias as a compatibility entry to a reviewed, ordered
  free-model Routing Combo, not as an implicit Cline/Zen/provider failover
  loop. Migrate existing free-chain order into qualified family entries where
  possible. Existing combo emergency fallback must point to an explicit ordered
  combo (or be disabled/reported for review); it must not invoke an invisible
  cross-family free chain.
- Preserve raw model spelling and alias-rewrite rules themselves; the
  deliberate behavior change is that an unqualified request no longer fans out
  to multiple provider families. Existing named aliases continue to resolve,
  with their configured family target enforced strictly.
- Requested and actual provider-instance identities remain available in routing
  previews/logs; the client-facing family alias remains the requested model.

### Routing Combos

- The picker groups by provider family and lists one offering per family/model,
  with account/instance availability shown as details.
- Selecting a family-qualified ID stores a family pin, not an arbitrarily chosen
  instance. Two entries with the same raw ID but different families are valid
  and remain distinct in the ordered combo.
- New combo entries are provider-family-specific. A combo that needs
  cross-provider fallback adds one qualified family/model entry per ordered
  attempt. The UI previews the selected family's candidate instances and the
  exact attempt order.
- Migrate existing automatic combo entries to explicit family entries when the
  old selected-family/order is determinable. If multiple old candidates make
  that order ambiguous, use existing provider preference where deterministic;
  otherwise record a migration item that requires operator review.
- Preserve combo IDs, display names, order, enabled state, and emergency intent.
  Resolve old explicit instance/source pins to the same instance. For old raw
  entries, expand candidate families in the old deterministic provider order;
  when that order depended on dynamic/random selection, stage a migration draft
  and require review rather than silently choosing a different order.
- Existing persisted instance-pinned entries remain exact instance pins when
  loaded. New family selections use an additive family field or equivalent
  unambiguous representation; they are not silently normalized into a
  different provider.

## Configuration UI direction

Keep the work focused on the provider connection/setup, Models, and Combos
screens. Reuse RouteNest's current design tokens, drawers, controls, save flows,
and responsive patterns; do not add a UI framework or redesign unrelated admin
pages.

- **Providers:** group provider records by family for identity visibility while
  keeping each instance, endpoint, and connection pool independently manageable.
  Show the immutable family ID, family alias, instance count, and account/model
  counts. New custom families are separate by default; joining an existing family
  is explicit. Preserve the existing login, import, discovery, approval, test,
  and explicit-save steps.
- **Models:** replace the ambiguous merged-ID primary rows with provider-family
  offering rows. Show the full qualified ID and raw upstream ID distinctly;
  include family-specific cost/access and capability evidence, with expandable
  instance/account availability. Provide a clear comparison path for same-raw-ID
  offerings from different families, and an explicit “default for unqualified
  ID” choice across those separate offerings.
- **Combos:** reuse the same provider-family choices and labels as Models. Show
  ordered attempts and candidate accounts/instances before save. Make each
  cross-family fallback attempt explicit by requiring its family identity.

Edits must state whether they affect a family, one provider instance, or one
account connection. No secret values are added to projections. Keyboard,
screen-reader, theme, and mobile behavior follow the existing admin standards.

## Backward compatibility and migration

- Preserve legacy provider records, connection IDs, raw upstream model IDs,
  global model aliases, fallback references, combo entries, and request
  endpoints. Preserve raw model spelling, but replace implicit cross-family
  routing with one designated default family per raw model.
- Add stable provider-family identity and family namespace projection without
  rewriting account/credential identity or provider-instance offering state.
- Map known legacy instances to their immutable built-in definition family.
  Give each legacy custom instance a distinct immutable family ID by default;
  same-name records are not auto-merged. Offer explicit grouping during
  migration where the operator confirms they share a family.
- Preserve every old instance namespace and its exact target. Allocate one
  canonical family prefix separately; never repoint an old instance prefix at
  another instance or family.
- Create one default-family mapping per raw model. Auto-migrate a model when
  existing saved configuration yields one unambiguous family. If multiple
  families serve it and no saved preference identifies one, mark it “needs
  decision” and do not select another family at runtime. Show candidate
  families, their costs/access, and eligible accounts in the migration UI.
- For legacy unqualified model aliases, retain their alias name and target
  spelling, then resolve the target through the migrated per-model default.
  Preserve explicitly provider-pinned aliases against their exact legacy
  instance where possible; if a display-name pin spans several custom families,
  report the ambiguity for review.
- Keep same-family raw entries in the global fallback chain pinned to the
  original request's family. Convert legacy cross-family fallback intentions
  into an ordered combo draft. Convert the built-in `free` chain and combo
  emergency-fallback intent into explicit qualified combo entries; if family
  order cannot be recovered safely, require review before activation.
- Migrate saved combo entries in place only when their exact old target/order
  can be represented. Explicit instance pins remain exact. Expand automatic
  raw entries to qualified family entries in their previous deterministic
  provider order; create a review item if prior order depended on random or
  changing strategy state. Preserve combo IDs and user-visible settings.
- Persist family IDs, family prefixes, and default-family mappings only after
  the whole migration validates and saves successfully. Keep an actionable
  report with applied, ambiguous, and failed items, and provide safe retry.
- A disabled/deleted provider family remains reserved and cannot be captured by
  a subsequently added unrelated provider. Disabling/deleting one instance
  removes only that instance's candidates; another instance in the same family
  can continue to serve the family offering.
- Provider family IDs are immutable. Renaming a family changes its display
  label, not its ID or prefix. A deliberate reassignment is a reviewed migration
  that updates instance membership and reports affected defaults, aliases, and
  combos.

## Verification and acceptance criteria

Automated tests must prove:

1. Two provider families declaring the same raw ID produce two qualified public
   model IDs, two Catalog rows, distinct metadata, and independent access/price
   state.
2. Multiple connections and multiple provider instances in one family produce
   one family/model identity and a complete, eligible account/instance route
   set.
3. Direct requests to each qualified ID reach only the selected family, apply
   each instance's upstream model mapping, and fail closed when that family is
   unavailable.
4. An unqualified raw ID uses exactly its configured default family. Failed or
   exhausted routes do not cross to another family. Missing/ambiguous defaults
   surface as configuration errors.
5. All automatic cross-family fallback paths (global chain, `free` alias,
   Zen/Cline transitions, provider-to-Cline transitions, and scope replacement)
   are constrained to one family or removed. Controlled-upstream tests cover
   each boundary.
6. A combo may contain both provider families for the same raw model, preserves
   order and family preference, and does not duplicate entries for same-family
   accounts. Opt-in emergency fallback is explicit and ordered.
7. Discovery, provider save, refresh, model approval, disable/delete, restart,
   rename, family reassignment, namespace collision, default preference, and
   old-config migration retain correct family, instance, and account identity.
8. Legacy alias rewrite precedence/targets and saved combo IDs, explicit pins,
   order, enablement, and emergency intent are preserved when representable;
   ambiguous migrations are reported without silently selecting a family.
9. UI tests cover Connect Provider family selection/prefix preview, Catalog
   grouping/default-family choice and account details, combo selection/order and
   route preview, migration report/review, and responsive/accessibility
   contracts.
10. Existing Go tests, Node tests, admin UI contracts, and controlled-upstream
   integration tests pass. Live third-party inference is not required for the
   release gate; no provider secrets may appear in logs or model projections.

## Out of scope

- Replacing provider credentials, account pooling, or instance-level routing
  state with one shared account store.
- Automatically merging provider-specific prices or capability evidence into a
  single global value.
- Rebuilding unrelated admin sections or changing authentication, API
  protocols, account rotation semantics, or provider adapters.
