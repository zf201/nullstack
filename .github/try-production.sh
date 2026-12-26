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

# Production refuses the example of a sender, and wants backups. So the build takes a
# changed copy of settings.go, and the project stays as it is.
settings=internal/settings/settings.go
sed -e '/MailFrom = /s/@example\.com/@demo.invalid/' -e 's/UsesBackups = true/UsesBackups = false/' "$settings" > "$work/settings.go"
grep -q 'MailFrom = .*@demo\.invalid' "$work/settings.go" || { echo "MailFrom was not changed"; exit 1; }
grep -q 'UsesBackups = false' "$work/settings.go" || { echo "UsesBackups was not changed"; exit 1; }
printf '{"Replace": {"%s": "%s"}}' "$settings" "$work/settings.go" > "$work/overlay.json"

npm run build --prefix web
go build -overlay "$work/overlay.json" -o "$work/app" ./cmd/app

export ENV=production BASE_URL=https://demo.example.com PORT="${PORT:-8080}"
export SMTP_URL=smtp://127.0.0.1:25 # no mail is sent
APP_KEY=$(openssl rand -base64 32)
PROXY_SECRET=$(openssl rand -hex 32)
export APP_KEY PROXY_SECRET LOG_FILE=""
"$work/app" check
"$work/app" migrate
"$work/app" status --json | tee "$work/status"
grep -q '"database":"ok","pendingMigrations":\[\],' "$work/status" || { echo "the status is not good"; exit 1; }
"$work/app" serve &
app=$!

# fetch <path> <status> <content type>, as the web server in front would. Another
# secret can be set before it.
fetch() {
  local answer
  answer=$(curl --header "X-Proxy-Secret: ${secret-$PROXY_SECRET}" --silent --show-error --max-time 10 --retry 20 --retry-delay 1 --retry-connrefused \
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

# Without the secret only the scripts of the server get an answer.
secret="" fetch / 403 text/plain
secret=wrong fetch /api/customers 403 text/plain
secret="" fetch /health 200 application/json

# The next version takes the same port, and then the old one stops.
old=$app
"$work/app" serve --no-jobs >"$work/next.log" 2>&1 &
app=$!
for _ in $(seq 100); do ! grep -q '"msg":"listening"' "$work/next.log" || break; sleep 0.1; done
kill "$old"
wait "$old"
fetch /health 200 application/json
fetch / 200 text/html

kill "$app"
wait "$app" # fails if the app does not end well
app=""
echo "the app works in production"
