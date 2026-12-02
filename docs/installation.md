# Installing RouteNest

This guide covers the desktop applications, the headless Linux binary, Debian and
RPM packages, WSL, first administrator setup, upgrades, backups and removal.

> **Availability:** the v0.3.0 release publishes desktop archives, headless
> Linux binaries for amd64 and arm64, Debian/Ubuntu packages for amd64 and arm64,
> and an x86_64 RPM. Later releases are expected to keep this layout. Always use
> the asset list on the release page and the documentation at that tag; if a
> build is not listed, build from source with Go 1.26 or newer.

## Artifacts

| Artifact | Platform | Runtime |
| --- | --- | --- |
| `routenest_<version>_windows_amd64.zip` | Windows x64 desktop | Microsoft Edge WebView2 Runtime |
| `routenest_<version>_darwin_arm64.tar.gz` | macOS Apple Silicon desktop | macOS WKWebView |
| `routenest_<version>_linux_amd64.tar.gz` | Linux x64 desktop | GTK 3 and WebKitGTK **4.0** |
| `routenest_<version>_headless_linux_amd64` | Linux amd64 server | None beyond the kernel |
| `routenest_<version>_headless_linux_arm64` | Linux arm64 server | None beyond the kernel |
| `routenest_<version>_headless_linux_amd64.deb` | Debian/Ubuntu amd64 | systemd recommended, manual start supported |
| `routenest_<version>_headless_linux_arm64.deb` | Debian/Ubuntu arm64 | systemd recommended, manual start supported |
| `routenest_<version>_headless_linux_amd64.rpm` | Fedora/RHEL-compatible amd64 | systemd recommended, manual start supported |

The RPM is published for x86_64; arm64 users can use the raw binary or the `.deb`. The headless binary is the same Go backend and embedded administrator console as
the desktop build. It has no GTK, WebKit, Wails, Node.js, database or sidecar
requirement and runs on SSH-only hosts and WSL.

The v0.3.0 desktop archives contain only the executable, `LICENSE` and
`THIRD_PARTY_NOTICES.md`. They do not contain a README, changelog or installation
guide. The immutable v0.2.0 archives still include `README.md`; use this guide,
the release description and the tagged documentation instead.

## Verify before installing

Download the artifact, its matching `.spdx.json` SBOM (where published) and
`SHA256SUMS` from the same release. Verify checksums first, then GitHub build
attestations and immutable release binding. The exact commands are in
[RELEASE_NOTES.md](../RELEASE_NOTES.md#install-and-verify).

Do not install an artifact whose checksum, SBOM or attestation does not match.
Never use a one-line installer that downloads and executes a binary without these
checks.

## Desktop applications

1. Verify and extract the archive for your platform.
2. Run `routenest-desktop.exe` (Windows) or `routenest-desktop` (macOS/Linux).
3. On a confirmed fresh installation, complete the native password setup and save
   the recovery code shown once.
4. Connect a provider, enable a model and create a client API key.

Windows builds are unsigned; macOS builds are not notarized. SmartScreen or
Gatekeeper may warn. Approve only the verified file and do not disable system-wide
protections. Linux desktop needs GTK 3 and WebKitGTK 4.0; WebKitGTK 4.1 alone is
not sufficient.

The desktop app serves the gateway on loopback and stops it when the window
closes. For a server or SSH-only machine, use the headless artifacts below.

## Headless Linux

### Standalone binary

The v0.3.0 release publishes a raw executable per architecture. No extraction is
required. Select the binary that matches the host; do not run an amd64 binary on
an arm64 host.

```bash
arch=amd64          # replace with arm64 on 64-bit ARM
base=routenest_<version>_headless_linux_${arch}
chmod +x "$base"
mkdir -p "$HOME/routenest-data"
```

Run first-time setup in a **local controlling terminal** as the owner of the data
directory:

```bash
ROUTENEST_DATA_DIR="$HOME/routenest-data" "./$base" auth setup
```

The command prints one installation-specific bootstrap secret and writes only its
verifier. It refuses an established, prepared, corrupt or uncertain installation.
Start the gateway afterwards, without a terminal-specific environment variable:

```bash
ROUTENEST_DATA_DIR="$HOME/routenest-data" "./$base" -host 127.0.0.1 -port 3457
```

Open the administrator console through an SSH tunnel, or from a WSL browser using
`http://127.0.0.1:3457/admin/`. Enter the one-time secret, create a permanent
password and save the recovery code.

If a terminal is genuinely unavailable, the existing one-start alternative is:

```bash
ROUTENEST_DATA_DIR=/srv/routenest ROUTENEST_ADMIN_BOOTSTRAP_PASSWORD='<random private value>' \
  ROUTENEST_INITIALIZE_EMPTY_ACCOUNT_STORE=true \
  "./$base" -host 127.0.0.1 -port 3457
```

Use that only once, supply the value privately, and remove both variables after
setup. Never commit the secret or place it in a service unit. Bootstrap values and any
initialization flag are not password-reset mechanisms.

### Build from source

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags="-s -w" -o routenest .
```

The binary works with or without a graphical session. To build for arm64, set
`GOARCH=arm64`.

## Debian and Ubuntu packages

The package installs:

- `/usr/bin/routenest`
- `/usr/lib/systemd/system/routenest.service`
- `/etc/routenest/routenest.env` (sample configuration, no secrets)
- `LICENSE` and `THIRD_PARTY_NOTICES.md` under `/usr/share/doc/routenest/`

It creates a restricted `routenest` system account and a private
`/var/lib/routenest` data directory. The unit listens on `127.0.0.1:3457` and
applies systemd hardening.

```bash
arch=amd64          # replace with arm64 on 64-bit ARM
base=routenest_<version>_headless_linux_${arch}
sudo apt install "./${base}.deb"
sudo -u routenest ROUTENEST_DATA_DIR=/var/lib/routenest routenest auth setup
sudo systemctl restart routenest
systemctl status routenest
```

The package manager runs as root. Run `auth setup` as the restricted `routenest`
service user that owns `/var/lib/routenest`, never as root. The command prints the
one-time bootstrap secret in that local terminal. Open the console through an SSH
tunnel or local browser, enter the secret, create a permanent administrator
password and save the recovery code shown once.

The first service start on a fresh install is intentionally skipped until setup
creates the client-key store. Run `auth setup` first, then restart. Existing data
is preserved on upgrade and ordinary removal.

## Fedora and RHEL-compatible packages

```bash
base=routenest_<version>_headless_linux_amd64
sudo dnf install "./${base}.rpm"
sudo -u routenest ROUTENEST_DATA_DIR=/var/lib/routenest routenest auth setup
sudo systemctl restart routenest
systemctl status routenest
```

The RPM is published for x86_64 only. Do not install it on an unsupported
architecture; ARM64 hosts should use the raw headless binary or the arm64 `.deb`.
The RPM installs the same paths, service account, private data directory and
hardened unit. Run `auth setup` as the `routenest` service user, then complete the
one-time browser setup and save the recovery code. On systems without systemd,
use the standalone binary and start it manually; the package does not install a
SysV init script.

## systemd management

```bash
sudo systemctl enable --now routenest   # after auth setup
sudo systemctl restart routenest
sudo systemctl stop routenest
journalctl -u routenest -f
```

The unit is installed enabled. A fresh install is skipped by its
`ConditionPathExists` check until `auth setup` initializes the data directory, so
an uninitialized install does not expose a partially configured service.

Administration remains loopback-only. For a browser on another machine:

```bash
ssh -N -L 3457:127.0.0.1:3457 user@server
# then open http://127.0.0.1:3457/admin/ locally
```

For a hosted deployment, terminate TLS in a local reverse proxy and follow
[admin-security.md](admin-security.md). Non-loopback listening requires explicit
trusted-proxy mode, an exact canonical URL and narrow proxy CIDRs.

## WSL

WSL has two layers of configuration: the Windows-side WSL instance and the Linux
distribution. Enabling systemd is a property of the distribution, not the Windows
`.wslconfig` file.

### WSL with systemd

Create or edit `/etc/wsl.conf` **inside the Linux distribution**:

```ini
[boot]
systemd=true
```

Then restart the distribution from Windows so the setting applies:

```powershell
wsl --terminate <distro>
# or shut down every WSL distribution
wsl --shutdown
```

After it restarts, install the matching `.deb` package as described above, run
`auth setup` as the `routenest` service user, and restart the unit. Open the
console from a Windows browser at `http://127.0.0.1:3457/admin/`; WSL2 forwards
loopback to Windows by default.

Enabling systemd does not make RouteNest run continuously after the WSL
distribution is shut down. The service starts with that distribution instance.

### WSL without systemd

Use the raw binary and keep the process running in a terminal or under your own
supervisor:

```bash
arch=amd64          # replace with arm64 on 64-bit ARM
base=routenest_<version>_headless_linux_${arch}
mkdir -p "$HOME/routenest-data"
ROUTENEST_DATA_DIR="$HOME/routenest-data" "./$base" auth setup
ROUTENEST_DATA_DIR="$HOME/routenest-data" "./$base" -host 127.0.0.1 -port 3457
```

If Windows-to-WSL loopback forwarding is unavailable, use `wsl hostname -I` and an
SSH tunnel. Do not bind the gateway to a public interface merely to reach it.

### Remote SSH-only Linux

Use a headless binary or package on the server and keep administration
loopback-only. Bind a local tunnel from the client and open
`http://127.0.0.1:3457/admin/` there:

```bash
ssh -N -L 3457:127.0.0.1:3457 user@server
```

For a hosted deployment, terminate TLS in a local reverse proxy and follow
[admin-security.md](admin-security.md). Non-loopback listening requires explicit
trusted-proxy mode, an exact canonical URL and narrow proxy CIDRs.

## First administrator

There is no default or temporary password, and no shared installation secret.

- **Desktop:** native setup collects the permanent password and shows a recovery
  code once.
- **Headless with `auth setup`:** the command prints a one-time bootstrap secret in
  the local terminal. The console then collects the permanent password and shows
  the recovery code once.
- **Headless packages:** install as root, run `auth setup` as the `routenest`
  service user that owns `/var/lib/routenest`, restart the unit, then complete the
  browser setup and save the recovery code.
- **Docker/one-start alternative:** a privately supplied
  `ROUTENEST_ADMIN_BOOTSTRAP_PASSWORD` plus one-start empty-store authorization.

Check status without changing files while the service is stopped or running:

```bash
ROUTENEST_DATA_DIR=/var/lib/routenest routenest auth status
```

A prepared but incomplete install reports `bootstrap prepared`; the earlier secret
is the only way to finish that pending setup. To replace a lost credential, stop
every RouteNest process and run the offline recovery command as the data-directory
owner in a local terminal:

```bash
sudo systemctl stop routenest
sudo -u routenest ROUTENEST_DATA_DIR=/var/lib/routenest routenest auth recover
```

Recovery requires intact authority and revokes sessions and trusted desktop
devices. It is not the same as `auth setup` and cannot be used to reinitialize an
established install.

## Upgrade, backup and removal

Before upgrading:

1. Stop RouteNest (close the desktop window or `sudo systemctl stop routenest`).
2. Back up the entire data directory, not only the configuration file. For packages
   that is `/var/lib/routenest`; for a standalone binary it is the directory named
   by `ROUTENEST_DATA_DIR`.
3. Save the recovery code separately from the backup.
4. Verify the new artifact before installing or replacing anything.

Upgrade commands:

```bash
sudo apt install ./routenest_<new-version>_headless_linux_amd64.deb
# or
sudo dnf upgrade ./routenest_<new-version>_headless_linux_amd64.rpm
sudo systemctl restart routenest
```

Packages preserve `/var/lib/routenest` across upgrades and ordinary removal. For a
raw binary, replace only the executable and reuse the same data directory and OS
user. Never delete identity files or add initialization flags to reset an
established install. Downgrade only with the old executable and a complete
compatible backup.

Removal:

```bash
sudo apt remove routenest
# or
sudo dnf remove routenest
```

Removal does not delete `/var/lib/routenest`. After taking a backup, remove that
directory manually if you intend to destroy all provider credentials, client keys
and administrator state. Purging the Debian package removes the sample environment
file, not user data.

## Health checks

```bash
curl -fsS http://127.0.0.1:3457/health   # process liveness
curl -fsS http://127.0.0.1:3457/ready    # also requires client-auth storage
```

`/ready` failing after package installation usually means `auth setup` has not been
run, the data directory is missing, or the service is not running.

## Related documentation

- [Administrator security](admin-security.md)
- [API and provider configuration](api-configuration.md)
- [Release notes](../RELEASE_NOTES.md)
- [Desktop guide](../desktop/README.md)
