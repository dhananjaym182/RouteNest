# RouteNest — transient rate-limit retry and cooldown fixes

**Stable release.** Generic `"Too many requests"` responses retry the same
provider briefly before moving on, quota/free-usage limits still skip the
provider, successful calls clear stale transient cooldowns, and family errors
explain when a model is cooling down instead of claiming it has no enabled
route. Back up your data before upgrading. Desktop builds remain unsigned.

## Documentation

- [Installation guide](https://github.com/dhananjaym182/RouteNest/blob/main/docs/installation.md) — desktop, headless binary, `.deb`, `.rpm`, WSL, systemd, setup, upgrades and removal
- [API and provider configuration](https://github.com/dhananjaym182/RouteNest/blob/main/docs/api-configuration.md) — client keys, providers, models, routing and client examples
- [Administrator security](https://github.com/dhananjaym182/RouteNest/blob/main/docs/admin-security.md) — reverse proxy, OIDC/SAML, roles, recovery and trusted devices
- [Verification commands](#install-and-verify) — checksums, SBOMs, attestations and immutable release binding
- [Upgrade, backup and removal](https://github.com/dhananjaym182/RouteNest/blob/main/docs/installation.md#upgrade-backup-and-removal)
- [Troubleshooting and health checks](https://github.com/dhananjaym182/RouteNest/blob/main/docs/installation.md#health-checks)
- [Changelog](https://github.com/dhananjaym182/RouteNest/blob/main/CHANGELOG.md)

## Highlights

- **Same-provider retry for transient 429s.** For example, TokenRouter's
  `"Too many requests. Please try again later."` now replays the same provider
  and model up to two times with 1s/2s backoff instead of immediately disabling
  the route. After exhaustion, only a short 5-second cooldown applies, and long
  `Retry-After` values are capped rather than disabling for 30 minutes.
- **Quota responses are not retried.** `FreeUsageLimitError` and quota/usage/time
  limit responses still skip the provider and move to the next combo entry,
  while honoring quota reset or retry-after evidence.
- **Successful calls clear stale cooldowns.** A successful retry or provider
  Test clears transient cooldown state for that provider/model, so a working
  route is not left blocked.
- **Clearer family errors.** Provider-family failures now report the real
  blocker, such as `cooling down until ...`, instead of the misleading `has no
  enabled route` message. Both legacy and enforce dispatch paths share the
  same retry and cooldown policy.

## Downloads

Every filename uses the version from the release tag, substituted into this
document when the release is created (`{{VERSION}}`).

### Desktop

| Platform | Artifact | Runtime requirements |
| --- | --- | --- |
| Windows x64 | `routenest_{{VERSION}}_windows_amd64.zip` | Microsoft Edge WebView2 Runtime |
| macOS Apple Silicon | `routenest_{{VERSION}}_darwin_arm64.tar.gz` | macOS with system WKWebView; built on macOS 15 |
| Linux x64 desktop | `routenest_{{VERSION}}_linux_amd64.tar.gz` | glibc desktop with GTK 3 and WebKitGTK **4.0** |

Desktop archives contain `routenest-desktop.exe` (Windows) or
`routenest-desktop` (macOS/Linux), plus `LICENSE` and
`THIRD_PARTY_NOTICES.md`. No README is included. Intel macOS is not published.

### Headless Linux

| Platform | Artifact | Notes |
| --- | --- | --- |
| Linux amd64 | `routenest_{{VERSION}}_headless_linux_amd64` | Raw static executable; no extraction |
| Linux arm64 | `routenest_{{VERSION}}_headless_linux_arm64` | Raw static executable; no extraction |
| Debian/Ubuntu amd64 | `routenest_{{VERSION}}_headless_linux_amd64.deb` | Installs binary, unit and docs |
| Debian/Ubuntu arm64 | `routenest_{{VERSION}}_headless_linux_arm64.deb` | Same layout |
| Fedora/RHEL x86_64 | `routenest_{{VERSION}}_headless_linux_amd64.rpm` | Installs binary, unit and docs |

The RPM is published for x86_64 only; arm64 users can use the raw binary or `.deb`. Each headless executable has a matching `.spdx.json` SBOM. `SHA256SUMS` covers
every archive, executable, package and SBOM. GitHub build attestations cover the
desktop SBOMs, the headless SBOMs and the manifest.

## Install and verify

Use GitHub CLI 2.97.0 or newer in an empty download directory. Verify checksums
before extracting or installing. Stop on a missing entry, mismatch, failed or
missing attestation.

### Headless binary

```bash
version={{VERSION}}
arch=amd64
base=routenest_${version}_headless_linux_${arch}
gh release download "v${version}" --repo dhananjaym182/RouteNest \
  --pattern "$base" --pattern "$base.spdx.json" --pattern SHA256SUMS
for file in "$base" "$base.spdx.json"; do
  awk -v file="$file" '$2 == file { print; n++ } END { if (n != 1) exit 1 }' SHA256SUMS | sha256sum --check -
done
for file in "$base" "$base.spdx.json" SHA256SUMS; do
  gh attestation verify "$file" --repo dhananjaym182/RouteNest \
    --signer-workflow dhananjaym182/RouteNest/.github/workflows/build.yml \
    --source-ref "refs/tags/v${version}"
done
chmod +x "$base"
mkdir -p "$HOME/routenest-data"
ROUTENEST_DATA_DIR="$HOME/routenest-data" "./$base" auth setup
ROUTENEST_DATA_DIR="$HOME/routenest-data" "./$base" -host 127.0.0.1 -port 3457
```

Open `http://127.0.0.1:3457/admin/` through an SSH tunnel, enter the one-time
secret from `auth setup`, create a permanent password and save the recovery code
shown once.

### Debian/Ubuntu package

```bash
version={{VERSION}}
arch=amd64
base=routenest_${version}_headless_linux_${arch}
gh release download "v${version}" --repo dhananjaym182/RouteNest \
  --pattern "$base.deb" --pattern "$base.spdx.json" --pattern SHA256SUMS
for file in "$base.deb" "$base.spdx.json"; do
  awk -v file="$file" '$2 == file { print; n++ } END { if (n != 1) exit 1 }' SHA256SUMS | sha256sum --check -
done
sudo apt install "./$base.deb"
sudo -u routenest ROUTENEST_DATA_DIR=/var/lib/routenest routenest auth setup
sudo systemctl restart routenest
```

### Fedora/RHEL package

```bash
version={{VERSION}}
arch=amd64
base=routenest_${version}_headless_linux_${arch}
gh release download "v${version}" --repo dhananjaym182/RouteNest \
  --pattern "$base.rpm" --pattern "$base.spdx.json" --pattern SHA256SUMS
for file in "$base.rpm" "$base.spdx.json"; do
  awk -v file="$file" '$2 == file { print; n++ } END { if (n != 1) exit 1 }' SHA256SUMS | sha256sum --check -
done
sudo dnf install "./$base.rpm"
sudo -u routenest ROUTENEST_DATA_DIR=/var/lib/routenest routenest auth setup
sudo systemctl restart routenest
```

### Immutable release binding

```bash
gh release verify "v${version}" --repo dhananjaym182/RouteNest
gh release verify-asset "v${version}" SHA256SUMS --repo dhananjaym182/RouteNest
```

The release must be immutable for those commands to succeed. Checksums verify
packaged bytes; attestations verify build provenance. Neither certifies code
safety, OS signing or provider compatibility.

## Setup and release caveats

- **No default password.** Desktop setup collects it natively. Headless package
  setup uses `routenest auth setup` in a local terminal. A one-start
  `ROUTENEST_ADMIN_BOOTSTRAP_PASSWORD` alternative exists for Docker or a genuinely
  terminal-less first start; supply it privately and remove it after setup.
  Initialization flags never reset an established install.
- **Service start is gated on setup.** A fresh package install is enabled but
  skipped by the unit's `ConditionPathExists` check until `auth setup` creates the
  client-key store. Run setup, then `systemctl restart routenest`.
- **Administration is loopback-only by default.** Use an SSH tunnel or a local TLS
  reverse proxy. Non-loopback administration requires trusted-proxy mode, an exact
  canonical URL and narrow proxy CIDRs; see the security guide.
- **Desktop signing.** Windows is unsigned; macOS is not Developer ID-signed or
  notarized. SmartScreen or Gatekeeper may warn. Verify first, then approve only
  the trusted file; do not disable system-wide protections.
- **Secrets are not encrypted at rest.** Provider credentials, refresh tokens and
  client keys are protected by filesystem permissions. Secure the data directory
  and backups. OS-vault protection applies to desktop-trust credentials only.
- **Provider presets are templates, not certification.** Verify each provider with
  a small request. Free-first/free-only labels are not zero-cost guarantees. Follow
  upstream terms, entitlements and pricing. Cline account access is unofficial.
- **Translated endpoints are best-effort adapters.** OpenAI Responses, Anthropic
  and Gemini upstreams receive translated requests, and their answers are
  converted back to OpenAI chat format. The translated upstream call is
  non-streamed; clients still receive a chat SSE stream. Provider features that
  cannot be expressed as chat completions (native batch, audio or embeddings,
  exact Gemini tool-call IDs) are not preserved. Responses remains a subset
  backed by chat completions, and structured-output normalization is not
  guaranteed.
- **Package support.** Automatic service management requires systemd. On systems
  without systemd, use the raw executable and supervise it yourself. Data in
  `/var/lib/routenest` survives upgrades and ordinary package removal.

## Upgrade and validation scope

Stop every RouteNest process before replacing files. Back up the entire selected
data directory, including `.routenest-accounts.json` with its `.initialized`
witness and the administrator snapshot with its journal. Save the recovery code
separately. For packages, upgrade with `apt` or `dnf`; `/var/lib/routenest` is
preserved. For desktop, replace only the executable and reuse the same data
directory and OS user. Never use first-run flags to reset an established install.

CI is configured for Go tests, vet and race on Linux/Windows; frontend and
localization checks; Docker persistence smoke; authenticated Chromium journeys;
desktop bridge simulations; native desktop builds; headless Linux cross-builds;
Debian and RPM packaging; windowless `/ready` self-checks; SBOM generation; exact
asset inventory validation; checksums; and tag-bound attestations. Consult the
tagged run for actual results. These checks do not certify packaged WebViews,
real OS credential stores, every distribution version, signed desktop upgrades or
every live provider.
