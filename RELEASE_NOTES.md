# RouteNest — OAuth provider catalogue and credential UI fixes

**Stable release.** This build completes the declared catalogues for WorkBuddy,
CodeBuddy and the other login presets, matches a connected account to its
provider even after a base-URL edit, seeds the declared catalogue when a
provider is created, and probes past account-gated models on connectivity
tests. The provider editor now separates API-key and OAuth credentials into two
explicit cards. Headless Linux, Debian and RPM packaging carry forward. Back up
existing data before upgrading. Desktop artifacts remain unsigned as described
below.

## Documentation

- [Installation guide](https://github.com/dhananjaym182/RouteNest/blob/main/docs/installation.md) — desktop, headless binary, `.deb`, `.rpm`, WSL, systemd, setup, upgrades and removal
- [API and provider configuration](https://github.com/dhananjaym182/RouteNest/blob/main/docs/api-configuration.md) — client keys, providers, models, routing and client examples
- [Administrator security](https://github.com/dhananjaym182/RouteNest/blob/main/docs/admin-security.md) — reverse proxy, OIDC/SAML, roles, recovery and trusted devices
- [Verification commands](#install-and-verify) — checksums, SBOMs, attestations and immutable release binding
- [Upgrade, backup and removal](https://github.com/dhananjaym182/RouteNest/blob/main/docs/installation.md#upgrade-backup-and-removal)
- [Troubleshooting and health checks](https://github.com/dhananjaym182/RouteNest/blob/main/docs/installation.md#health-checks)
- [Changelog](https://github.com/dhananjaym182/RouteNest/blob/main/CHANGELOG.md)

## Highlights

- **A credential form that cannot be mixed up.** API Key and OAuth are two
  explicit cards in a dedicated "Connection and credentials" section. The API
  key field disappears in OAuth mode; the login panel and account picker
  disappear in API-key mode. API-only presets cannot bind OAuth accounts, and
  existing configurations migrate automatically on load.
- **Complete OAuth catalogues.** WorkBuddy, CodeBuddy CN/Intl and Qwen Chat ship
  the full reference model lists (WorkBuddy now has 19, CodeBuddy Intl 18 and
  CodeBuddy CN 17). Creating a provider from one of these presets seeds its
  catalogue, so a connected account is routable immediately after saving.
- **Connected accounts find their provider.** A credential tile matches the
  saved provider by definition and host, not only by exact base URL, so a
  provider stored with `/chat/completions` is still recognized and its
  "Manage models" action opens the existing provider instead of a blank form.
- **Connectivity tests that skip gated models.** Testing a saved provider
  probes up to four declared models and reports the first success. An account
  that cannot use WorkBuddy's `hy3` still verifies through `glm-5.3` and the
  result names the model that answered.
- **Reliable upstream dialing on restrictive networks.** Some CDNs answer DNS
  with `0.0.0.1` for clients whose region they cannot determine, and WSL adds
  unreachable NAT64 addresses. The shared outbound transport now drops
  unroutable addresses, prefers reachable IPv4, and falls back to the domain's
  CDN-edge alias when every direct answer is unusable — device-code logins for
  WorkBuddy and CodeBuddy no longer fail with "connection refused" on such
  networks. Ordinary DNS failures keep their original error messages.
- **Desktop UI pass.** The OAuth account picker only lists accounts for the
  selected service, editing an existing OAuth provider offers connect/re-login
  actions, account rows are aligned, the pending-model badge fits its column,
  completed setup steps show a real check icon, and the provider table and
  egress-proxy page no longer crowd their labels.
- **Validated account binding.** Save, preview and discovery reject accounts
  whose service does not match the provider definition, and the editor only
  offers matching accounts. Deleting the last account leaves the provider saved
  and editable instead of locking it.
- **Carried forward.** Searchable provider setup, one-click configure from a
  connected account, compaction that stays off when disabled, headless Linux
  amd64/arm64 executables, Debian and RPM packages, hardened systemd unit and
  `auth setup`, clean desktop archives, gateway diagnostics, live routing
  preview, one-click Claude Code setup, estimated-token context savings and the
  deterministic verification pipeline.

## Downloads

The release tag determines the version in every filename. The examples below use
`0.3.0`; substitute the actual tag without its leading `v`.

### Desktop

| Platform | Artifact | Runtime requirements |
| --- | --- | --- |
| Windows x64 | `routenest_0.3.0_windows_amd64.zip` | Microsoft Edge WebView2 Runtime |
| macOS Apple Silicon | `routenest_0.3.0_darwin_arm64.tar.gz` | macOS with system WKWebView; built on macOS 15 |
| Linux x64 desktop | `routenest_0.3.0_linux_amd64.tar.gz` | glibc desktop with GTK 3 and WebKitGTK **4.0** |

Desktop archives contain `routenest-desktop.exe` (Windows) or
`routenest-desktop` (macOS/Linux), plus `LICENSE` and
`THIRD_PARTY_NOTICES.md`. No README is included. Intel macOS is not published.

### Headless Linux

| Platform | Artifact | Notes |
| --- | --- | --- |
| Linux amd64 | `routenest_0.3.0_headless_linux_amd64` | Raw static executable; no extraction |
| Linux arm64 | `routenest_0.3.0_headless_linux_arm64` | Raw static executable; no extraction |
| Debian/Ubuntu amd64 | `routenest_0.3.0_headless_linux_amd64.deb` | Installs binary, unit and docs |
| Debian/Ubuntu arm64 | `routenest_0.3.0_headless_linux_arm64.deb` | Same layout |
| Fedora/RHEL x86_64 | `routenest_0.3.0_headless_linux_amd64.rpm` | Installs binary, unit and docs |

The RPM is published for x86_64 only; arm64 users can use the raw binary or `.deb`. Each headless executable has a matching `.spdx.json` SBOM. `SHA256SUMS` covers
every archive, executable, package and SBOM. GitHub build attestations cover the
desktop SBOMs, the headless SBOMs and the manifest.

## Install and verify

Use GitHub CLI 2.97.0 or newer in an empty download directory. Verify checksums
before extracting or installing. Stop on a missing entry, mismatch, failed or
missing attestation.

### Headless binary

```bash
version=0.3.0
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
version=0.3.0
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
version=0.3.0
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
- **Responses is a subset.** It is backed by chat completions. Non-text protocol
  translation and structured-output normalization are not guaranteed.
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
