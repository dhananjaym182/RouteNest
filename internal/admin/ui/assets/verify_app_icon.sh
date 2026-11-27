#!/bin/sh
# Verify the app icon standalone — palette reasoning check.
# This is informational only; not part of CI.

APP_ICON="internal/admin/ui/assets/icon.svg"

echo "=== app icon file ==="
ls -la "$APP_ICON"
echo "bytes: $(wc -c < "$APP_ICON")"

echo ""
echo "=== SVG structure (first 250 chars) ==="
head -c 250 "$APP_ICON"
echo
echo ""
echo "=== gradient stop colors (app brand) ==="
grep -oE 'stop-color="#[0-9A-Fa-f]{6}"' "$APP_ICON" | sort -u

echo ""
echo "=== purposes ==="
grep -oE '<!--[^>]*-->' "$APP_ICON" || true
