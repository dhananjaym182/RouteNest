#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 4 ]]; then
  echo "usage: $0 <version> <amd64|arm64> <binary> <output-dir>" >&2
  exit 2
fi
version=$1
arch=$2
binary=$3
outdir=$4
root_dir=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$outdir"
outdir=$(cd "$outdir" && pwd)
binary=$(cd "$(dirname "$binary")" && pwd)/$(basename "$binary")

case "$arch" in
  amd64) deb_arch=amd64; rpm_arch=x86_64 ;;
  arm64) deb_arch=arm64; rpm_arch=aarch64 ;;
  *) echo "unsupported architecture: $arch" >&2; exit 2 ;;
esac

base_version=${version%%-*}
prerelease=""
if [[ "$version" == *-* ]]; then
  prerelease=${version#*-}
  prerelease=${prerelease//[^0-9A-Za-z.+~]/.}
fi
if [[ -n "$prerelease" ]]; then
  deb_version="${base_version}~${prerelease}-1"
  rpm_version=$base_version
  rpm_release="0.${prerelease//-/.}"
else
  deb_version="${base_version}-1"
  rpm_version=$base_version
  rpm_release=1
fi

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
root="$stage/root"
mkdir -p "$root/usr/bin" "$root/usr/lib/systemd/system" "$root/usr/share/doc/routenest" "$root/etc/routenest" "$root/DEBIAN"
install -m 0755 "$binary" "$root/usr/bin/routenest"
install -m 0644 "$root_dir/packaging/systemd/routenest.service" "$root/usr/lib/systemd/system/routenest.service"
install -m 0644 "$root_dir/packaging/routenest.env" "$root/etc/routenest/routenest.env"
install -m 0644 "$root_dir/LICENSE" "$root/usr/share/doc/routenest/LICENSE"
install -m 0644 "$root_dir/THIRD_PARTY_NOTICES.md" "$root/usr/share/doc/routenest/THIRD_PARTY_NOTICES.md"

install -m 0755 "$root_dir/packaging/deb/postinst" "$root/DEBIAN/postinst"
install -m 0755 "$root_dir/packaging/deb/prerm" "$root/DEBIAN/prerm"
install -m 0755 "$root_dir/packaging/deb/postrm" "$root/DEBIAN/postrm"
cat > "$root/DEBIAN/control" <<EOF
Package: routenest
Version: $deb_version
Section: net
Priority: optional
Architecture: $deb_arch
Maintainer: RouteNest contributors <noreply@users.noreply.github.com>
Installed-Size: $(du -sk "$root/usr" | cut -f1)
Depends: ca-certificates
Homepage: https://github.com/dhananjaym182/RouteNest
Description: Self-hosted free-first AI API gateway
 RouteNest routes OpenAI, Anthropic and Responses-compatible clients across
 providers, pooled accounts and local runtimes. This headless package runs
 without GTK, WebKit or a graphical session and serves the embedded admin
 console on loopback by default.
EOF

if command -v dpkg-deb >/dev/null 2>&1; then
  echo "Building Debian package for $deb_arch..."
  dpkg-deb --build --root-owner-group "$root" "$outdir/routenest_${version}_headless_linux_${arch}.deb" >/dev/null
else
  echo "dpkg-deb is not installed; skipping Debian package." >&2
fi

rm -rf "$root/DEBIAN"

if [[ "${SKIP_RPM:-0}" == "1" ]]; then
  echo "RPM packaging disabled for this target." >&2
  exit 0
fi
if ! command -v rpmbuild >/dev/null 2>&1; then
  echo "rpmbuild not installed; skipping RPM package." >&2
  exit 0
fi

top="$stage/rpmbuild"
mkdir -p "$top/SPECS" "$top/BUILD" "$top/BUILDROOT" "$top/RPMS" "$top/SOURCES" "$top/SRPMS"
cp "$root_dir/packaging/rpm/routenest.spec" "$top/SPECS/routenest.spec"
echo "Building RPM package for $rpm_arch..."
target_args=()
if [[ "$rpm_arch" != "$(uname -m)" ]]; then
  target_args=(--target "$rpm_arch")
fi
rpmbuild -bb "$top/SPECS/routenest.spec" "${target_args[@]}" \
  --define "_topdir $top" \
  --define "rpm_version $rpm_version" \
  --define "rpm_release $rpm_release" \
  --define "rpm_arch $rpm_arch" \
  --define "stage_root $root" \
  --define "_unitdir /usr/lib/systemd/system" \
  --define "_build_id_links none" >/dev/null
rpm_file=$(find "$top/RPMS/$rpm_arch" -maxdepth 1 -type f -name '*.rpm' -print -quit)
test -n "$rpm_file"
cp "$rpm_file" "$outdir/routenest_${version}_headless_linux_${arch}.rpm"

echo "Packages:"
shopt -s nullglob
ls -l "$outdir"/routenest_${version}_headless_linux_${arch}.deb "$outdir"/routenest_${version}_headless_linux_${arch}.rpm 2>/dev/null || true
