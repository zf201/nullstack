#!/usr/bin/env bash
# Keeps null make module and the example from growing apart: makes merchants, a module
# with the fields of customers, and compares the two. What may differ is recorded in
# example.diff: the example has rules of its own.
#
# It does not compare the tests, of which the example has more, jobs.go, and the lines
# in app.go, App.tsx and nav.ts. The fields that customers do not have, and
# --belongs-to, are only tried by null check in a new project.
#
#   .github/compare-example.sh <folder of a project>            fails if something else differs
#   .github/compare-example.sh <folder of a project> --record   writes example.diff again
#
# It adds merchants to the project, so give it a copy.
set -euo pipefail
recorded=$(cd "$(dirname "$0")" && pwd)/example.diff
cd "$1"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The word is as long as customers, so nothing is aligned or broken differently.
go run ./cmd/dev make module merchants --owner everyone --fields "name:string email:email status:lead|active|former notes:text?" >/dev/null

collect() { # <name of the module> <type>
  mkdir -p "$work/$1"
  cp internal/modules/"$1"/*.* web/src/features/"$1"/*.* web/src/pages/"$2"*Page.tsx "$work/$1/"
  # The table of customers grew in two migrations.
  cat db/migrations/*_"${1%s}"*.sql >"$work/$1/migrations.sql"
  rm -f "$work/$1"/*test* "$work/$1"/jobs.go
  for file in "$work/$1"/*; do
    # The path of the project's Go code is another one in every project.
    sed "s/merchant/customer/g; s/Merchant/Customer/g; s#\"$(go list -m)/#\"example.com/app/#" "$file" >"$file.new"
    rm "$file"
    mv "$file.new" "$work/$1/$(basename "$file" | sed 's/merchant/customer/; s/Merchant/Customer/')"
  done
}
collect customers Customer
collect merchants Merchant

# Without line numbers, which change with everything above.
(cd "$work" && diff -r -N -U0 merchants customers || true) | grep -v '^@@ \|^+++ ' | sed 's/^--- merchants\/\([^[:space:]]*\).*/=== \1/' | grep -v '^diff ' >"$work/diff"
if [ "${2:-}" = --record ]; then
  cp "$work/diff" "$recorded"
elif ! diff "$recorded" "$work/diff"; then
  echo
  echo "The example and null make module have grown apart (< recorded, > now)."
  echo "Make the same change in template/cmd/dev/module and in customers. If they should"
  echo "differ, record it: .github/compare-example.sh <folder of a project> --record"
  exit 1
fi
echo "null make module writes what the example shows"
