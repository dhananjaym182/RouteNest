#!/usr/bin/env bash
set -euo pipefail
BASE="https://dhananjaym182.github.io/RouteNest"

echo "=== Deployed asset inventory ==="
echo " Checking from $(date -u)"
for p in /favicon.ico /apple-touch-icon.png /assets/images/logo.svg /assets/images/icon.svg /assets/images/icon.png /assets/images/icon-512.png; do
  status=$(curl -sIL "$BASE$p" | grep -iE "HTTP/" | tail -1 | awk '{print $2}')
  size=$(curl -sIL "$BASE$p" | grep -i "content-length" | tail -1 | awk '{print $2}')
  echo "$p => HTTP $status, $size bytes"
done

echo
echo "=== Logo / icon integrity ==="
remote_bytes=$(curl -sL "$BASE/assets/images/logo.svg" | wc -c)
app_bytes=$(wc -c < internal/admin/ui/assets/icon.svg)
echo "remote logo.svg: $remote_bytes bytes"
echo "app icon.svg:    $app_bytes bytes"
if [ "$remote_bytes" = "$app_bytes" ]; then
  echo "OK: deployed /logo.svg matches internal/app icon.svg (byte-identical)"
else
  echo "MISMATCH: remote has $remote_bytes bytes, app has $app_bytes bytes"
fi
