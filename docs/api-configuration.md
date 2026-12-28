# API and provider configuration

This guide is the shortest verified path from a running RouteNest instance to a
client request. The administrator console is the source of truth for the options
it exposes; provider presets are templates, not certification.

## Open the console

- Desktop: the app opens the console automatically.
- Headless/package: `http://127.0.0.1:3457/admin/` through a local SSH tunnel.
- Docker: the sample compose file publishes only host loopback.

Complete first-run administrator setup before adding providers. See
[installation.md](installation.md#first-administrator).

## Create a client API key

1. Open **API Keys & Security**.
2. Create a client key and copy it when shown.
3. Store it in the client environment, not in a repository.

Client keys authenticate `/v1/*`. They never grant administrator access. Until at
least one validated key exists, key-wrapped model and inference routes accept
anonymous requests for compatibility; create a key before exposing the gateway to
anything but a trusted local user.

Every protocol uses the same port (default `3457`). Send the key as
`Authorization: Bearer <key>` or `x-api-key: <key>`.

## Connect a provider

Open **Providers** and choose one of:

- A built-in preset with an API key.
- A custom OpenAI-compatible endpoint.
- A local runtime such as Ollama, vLLM or LM Studio.
- A Cline account pool or native OpenCode Zen, where supported.

Enter the base URL and credential, or complete the browser/device login. Use
**Test** where the editor offers it. Per-provider egress and free-only handling live
in the same editor.

Provider definitions and presets are configuration templates. Verify each provider
with a small request before relying on it. Free labels are routing signals, not a
zero-cost guarantee.

## Approve models

Open **Models & Offerings**. Normal navigation opens **Model Catalog**. A shortcut
to a specific provider or model can open **Provider availability** directly.
After saving an enabled provider, each of its declared models appears under its
provider group, including IDs shared with another provider. A login alone does
not create a provider instance.

The catalog groups selectable models by **provider family + raw model ID**.
Different families remain separate even when their names, endpoints or model IDs
match. A new custom provider creates a new immutable family unless you explicitly
join an existing one. Instances and their account/connection pools remain separate
inside the family; upstream mappings, access, pricing and cooldown facts belong to
each instance, not to a shared raw-model row.

1. Run or review model discovery. New entries wait in a batch for approval.
2. Enable the models you trust and set a default model.
3. Reject or remove models you do not want. Removing a model cleans up combos and
   routes that referenced it.

Use **Route check** to inspect the configuration behind a model. It reads existing
configuration and stored records; it does not predict a future request.

## Set routing policy

Open **Routing Policy** and **Routing Combos**:

- Rotation strategy: `round_robin`, `fill` or `random` for pooled accounts.
- Per-model cooldowns for upstream `402` and `429` responses.
- Ordered combos: entries are tried in order; unhealthy entries are skipped.
- Global model fallback chain: restricted to the originally selected family.
- Emergency combo fallback: opt-in and requires a named, enabled target combo.
- Optional session affinity.
- Free-only filtering and per-provider free handling.
- Aliases and `model@ProviderName` pinning.

A pinned model fails with an error instead of silently switching provider. This is
intentional: a pin is a routing constraint.

### Family-qualified models and bare-model defaults

Use a qualified ID returned by `/v1/models`, such as `op/<raw-model-id>` or the
custom family's reserved prefix. It selects only instances/accounts in that
family. A bare raw ID uses exactly the family selected by **Default for bare model
ID** in the catalog. Missing or stale defaults fail closed; another cheaper or
healthy family is not an implicit fallback. Existing exact-instance namespaces
and saved instance pins keep targeting that instance.

Cross-family fallback is explicit: add each family/model as its own ordered combo
entry. Legacy unpinned combo entries stay model-level and may use any enabled
family that serves that raw model; an explicit `providerFamilyId` pin stays
isolated to that family. The `free` compatibility ID also uses a visible,
editable **Managed free route** combo. It is disabled until an operator reviews
its ordered family entries; it no longer expands a hidden global free-model
chain.

For an existing installation, use the admin migration API
(`GET /admin/api/provider-families/migration`, then
`POST /admin/api/provider-families/migration/apply`).
Review ambiguous bare defaults and legacy combo entries, choose the free-route
order (or explicitly disable it), then apply. Same-name custom providers are not
merged automatically. Migration preserves unambiguous aliases and exact instance
pins, journals changes across stores, and can be retried after an interrupted
apply. Family IDs and prefixes remain reserved, including after deletion.

**Automatic context compaction** is a global setting under **Providers → OpenCode
Zen**. New installations and configurations without `compaction.auto` leave it off.
Upgrades preserve an existing `true` or `false`. With it off, RouteNest skips
automatic summaries, truncation on retry and client-requested history edits.
If a provider reports a full context and routing cannot serve the request, the
client receives HTTP 400 with `error.code: "context_length_exceeded"`. A client
can still compact its own history before it calls RouteNest.

Context savings are independently opt-in and live under **Runtime Tuning → Context Savings** in
the routing workspace. The exact labels and the bypass header are documented in
[README.md § Context savings](../README.md#context-savings).

## Connect a client

Use a model ID returned by `/v1/models`, or the name of an enabled combo.

```bash
export ROUTENEST_KEY="<key generated in the console>"
curl http://127.0.0.1:3457/v1/models \
  -H "Authorization: Bearer $ROUTENEST_KEY"
```

### OpenAI-compatible

```bash
curl http://127.0.0.1:3457/v1/chat/completions \
  -H "Authorization: Bearer $ROUTENEST_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"<model-or-combo>","messages":[{"role":"user","content":"hi"}]}'
```

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://127.0.0.1:3457/v1",
    api_key="<key generated in the console>",
)
```

The Responses API is a chat-completions-backed subset, not the full OpenAI API.
Non-text translation and structured-output normalization are not guaranteed.

### Anthropic-compatible, including Claude Code

```bash
curl http://127.0.0.1:3457/v1/messages \
  -H "x-api-key: $ROUTENEST_KEY" \
  -H "anthropic-version: 2023-06-01" \
  -H "Content-Type: application/json" \
  -d '{"model":"<model-or-combo>","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}'

export ANTHROPIC_BASE_URL=http://127.0.0.1:3457
export ANTHROPIC_AUTH_TOKEN="$ROUTENEST_KEY"
```

Anthropic clients use the gateway root as the base URL; OpenAI clients use `/v1`.

### Request a thinking level

Inspect `GET /v1/models` (also `/models`). When known, `thinking_levels` and
`supported_reasoning_efforts` list selectable modes, `supported_reasoning_levels`
contains effort objects, and `reasoning` is true. Shared IDs and combos list
common modes. Use a provider-qualified ID to see one offering's choices. Some
clients require their own variant configuration to display these fields.

| Endpoint | Example request fields |
| --- | --- |
| `/v1/chat/completions` | `"reasoning_effort": "high"` |
| `/v1/responses` | `"reasoning": {"effort": "xhigh", "summary": "auto"}` |
| `/v1/messages` | `"thinking": {"type": "adaptive"}, "output_config": {"effort": "max"}` |

Exact declared levels win. `normal` can map to `medium`, and `ultra` can map to
`max`, `xhigh` or `high` depending on the offering. Unsupported efforts without a
mapping are omitted. `none` and `off` request disabled thinking where supported;
some models always reason. Each fallback starts with the original request.
Older Claude models use token budgets below `max_tokens` (at least 1024 tokens);
newer models can use adaptive thinking. Gemini uses a model-specific level or
budget. On a stateless Chat route, send the full assistant call and matching
tool result. `previous_response_id` requires a native Responses upstream with
access to that response. Keep the provider and account stable across turns.

## Check the result

Open **Request Logs** and inspect the attempt: upstream, latency, tokens, outcome,
fallbacks and any context-savings receipt. **Usage & Quotas** shows limits and
cooldowns; **Provider Health** shows availability.

For example, `ultra → xhigh` means the client selected `ultra` and the gateway
sent `xhigh`. The detail view includes the upstream model ID and any translated
token budget. `Not sent` means there was no corresponding outbound control.
These fields describe the request; only the upstream controls the computation.
The new fields contain settings only and do not store generated reasoning text.

## Common problems

| Symptom | Check |
| --- | --- |
| `401` from the gateway | Client key missing, revoked, or sent with the wrong header. |
| Model not found | The model is not enabled, the combo is disabled, or the provider is unhealthy. |
| Request goes to an unexpected provider | A `model@ProviderName` pin, alias, combo order or fallback chain overrides the default. |
| Admin login unavailable | Administrator setup is incomplete, or the SSH tunnel is not forwarding port 3457. |
| `/ready` fails | Client-auth storage is not initialized; run the documented first-run setup. |

## Related documentation

- [Installation](installation.md)
- [Administrator security](admin-security.md)
- [How routing works](../README.md#how-routing-works)
- [Context savings](../README.md#context-savings)
- [API compatibility](../README.md#api-compatibility)
