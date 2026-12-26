#!/usr/bin/env bash
# Tests the settings with constants that all differ. In the template some are alike, such
# as UsesSMTP and UsesBackups, so its own tests would not notice if two were mixed up.
#
#   .github/test-settings.sh
set -euo pipefail
cd "$(dirname "$0")/../template"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

sed -e 's/^\tUsesBackups = true$/\tUsesBackups = false/' -e 's/^\tAlertEmail = ""$/\tAlertEmail = "alert@shop.test"/' \
  internal/settings/settings.go > "$work/settings.go"
changed=$(diff internal/settings/settings.go "$work/settings.go" | grep -c '^>' || true)
[ "$changed" = 2 ] || { echo "settings.go looks different now, correct this script"; exit 1; }
printf '{"Replace": {"%s": "%s"}}' "$PWD/internal/settings/settings.go" "$work/settings.go" > "$work/overlay.json"
go test -overlay "$work/overlay.json" ./internal/platform/config
