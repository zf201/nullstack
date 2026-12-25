#!/usr/bin/env bash
# Builds a project and runs it as on a server, and fetches what a browser would.
# DATABASE_URL has to name an empty database.
#
#   .github/try-production.sh <folder of the project>
set -euo pipefail
cd "$1"
work=$(mktemp -d)
app=""
trap '[ -z "$app" ] || kill "$app" 2>/dev/null || true; rm -rf "$work"' EXIT

npm run build --prefix web
go build -o "$work/app" ./cmd/app

export ENV=production BASE_URL=https://demo.example.com PORT="${PORT:-8080}"
export MAIL_FROM=app@example.com SMTP_URL=smtp://127.0.0.1:25 # no mail is sent
APP_KEY=$(openssl rand -base64 32)
export APP_KEY ALLOWED_ORIGINS="" CACHE_URL="" LOG_FILE="" BACKUP=off
"$work/app" migrate
"$work/app" serve &
app=$!

# fetch <path> <status> <content type>
fetch() {
  local answer
  answer=$(curl --silent --show-error --max-time 10 --retry 20 --retry-delay 1 --retry-connrefused \
    --dump-header "$work/headers" --output "$work/body" --write-out '%{http_code} %{content_type}' "http://127.0.0.1:$PORT$1")
  echo "$1: $answer"
  [[ $answer == "$2 $3"* ]] || { echo "want $2 $3"; exit 1; }
  grep -qi "^content-security-policy: default-src 'self';" "$work/headers" || { echo "no Content-Security-Policy"; exit 1; }
}

fetch / 200 text/html
script=$(grep -oE '/assets/[^"]+\.js' "$work/body" | head -n 1) || { echo "the page names no script"; exit 1; }
style=$(grep -oE '/assets/[^"]+\.css' "$work/body" | head -n 1) || { echo "the page names no style"; exit 1; }
fetch "$script" 200 text/javascript
fetch "$style" 200 text/css
fetch /api/customers 401 application/problem+json # nobody is signed in

kill "$app"
wait "$app" # fails if the app does not end well
app=""
echo "the app works in production"
