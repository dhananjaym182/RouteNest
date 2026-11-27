#!/usr/bin/env bash
set -euo pipefail
BASE="https://dhananjaym182.github.io/RouteNest"

echo "=== Deployed asset inventory ==="
declare -a paths=(
  "/favicon.ico"
  "/apple-touch-icon.png"
  "/assets/images/logo.svg"
  "/assets/images/icon.svg"
  "/assets/images/icon.png"
  "/assets/images/icon-512.png"
)

for p in "${paths[@]}"; do
  echo "--- $p ---"
  curl -sIL "$BASE$p" | grep -iE "HTTP/|content-type|content-length|location|etag" | sed 's/^/  /'
  echo
done

echo "=== Logo comparison ==="
curl -sL "$BASE/assets/images/logo.svg" -o /tmp/web-logo.svg
remote_bytes=$(wc -c < /tmp/web-logo.svg)
app_bytes=$(wc -c < internal/admin/ui/assets/icon.svg)
echo "remote bytes: $remote_bytes"
echo "app bytes:    $app_bytes"
if cmp -s /tmp/web-logo.svg internal/admin/ui/assets/icon.svg; then
  echo "MATCH: deployed /logo.svg is byte-identical to internal/admin/ui/assets/icon.svg"
else
  echo "DIFFER: deployed /logo.svg (remote) differs from internal/admin/ui/assets/icon.svg (app)"
  echo "  remote md5: $(md5sum /tmp/web-logo.svg | cut -d' ' -f1) ($remote_bytes bytes)"
  echo "  app    md5: $(md5sum internal/admin/ui/assets/icon.svg | cut -d' ' -f1) ($app_bytes bytes)"
fi
