Name:           routenest
Version:        %{rpm_version}
Release:        %{rpm_release}%{?dist}
Summary:        Self-hosted free-first AI API gateway
License:        MIT
URL:            https://github.com/dhananjaym182/RouteNest
Requires:       ca-certificates
BuildArch:      %{rpm_arch}
Source0:        routenest

%description
RouteNest is a self-hosted AI gateway for OpenAI, Anthropic and
Responses-compatible clients. The headless package runs without GTK, WebKit,
Wails or a graphical session and serves the embedded administrator console on
loopback by default.

%prep

%build

%install
rm -rf %{buildroot}
mkdir -p %{buildroot}
cp -a %{stage_root}/. %{buildroot}/

%pre
if ! getent group routenest >/dev/null 2>&1; then
    groupadd --system routenest
fi
if ! getent passwd routenest >/dev/null 2>&1; then
    useradd --system --gid routenest --home-dir /nonexistent \
        --no-create-home --shell /sbin/nologin routenest
fi
install -d -m 0700 -o routenest -g routenest /var/lib/routenest
install -d -m 0755 /etc/routenest

%post
if [ -d /run/systemd/system ]; then
    systemctl daemon-reload >/dev/null 2>&1 || true
    systemctl enable routenest.service >/dev/null 2>&1 || true
    # On a fresh install the unit condition skips this start until `auth setup`.
    systemctl start routenest.service >/dev/null 2>&1 || true
fi
cat <<'EOF'
RouteNest installed. Administration listens on 127.0.0.1:3457.
For first-time setup, run this as the service user in a local terminal:
  sudo -u routenest ROUTENEST_DATA_DIR=/var/lib/routenest routenest auth setup
Then start the service:
  sudo systemctl restart routenest
Open the console through an SSH tunnel:
  ssh -L 3457:127.0.0.1:3457 user@host
  http://127.0.0.1:3457/admin/
Existing data in /var/lib/routenest is preserved across upgrades.
EOF

%preun
if [ -d /run/systemd/system ]; then
    systemctl stop routenest.service >/dev/null 2>&1 || true
    if [ "$1" -eq 0 ]; then
        systemctl disable routenest.service >/dev/null 2>&1 || true
    fi
fi

%postun
if [ -d /run/systemd/system ]; then
    systemctl daemon-reload >/dev/null 2>&1 || true
fi

%files
/usr/bin/routenest
%{_unitdir}/routenest.service
%config(noreplace) /etc/routenest/routenest.env
/usr/share/doc/routenest/LICENSE
/usr/share/doc/routenest/THIRD_PARTY_NOTICES.md

%changelog
* Wed Dec 02 2026 RouteNest contributors - %{version}-%{release}
- Headless Linux package with a hardened systemd service.
