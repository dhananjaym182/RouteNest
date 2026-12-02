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

Open **Models & Offerings**:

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
- Global fallback chain: last resort when combos fail.
- Optional session affinity.
- Free-only filtering and per-provider free handling.
- Aliases and `model@ProviderName` pinning.

A pinned model fails with an error instead of silently switching provider. This is
intentional: a pin is a routing constraint.

Context savings are opt-in and live under **Runtime Tuning → Context Savings** in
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

## Check the result

Open **Request Logs** and inspect the attempt: upstream, latency, tokens, outcome,
fallbacks and any context-savings receipt. **Usage & Quotas** shows limits and
cooldowns; **Provider Health** shows availability.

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
