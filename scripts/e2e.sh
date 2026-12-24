#!/usr/bin/env bash
set -euo pipefail
tmp="$(mktemp -d)"
portless_bin="$(command -v portless)"
export PORTLESS_STATE_DIR="$tmp/state" PORTLESS_HTTPS=0 PORTLESS_PORT=21355
export XDG_CONFIG_HOME="$tmp/config" XDG_STATE_HOME="$tmp/gateway"
mkdir -p "$PORTLESS_STATE_DIR"
cleanup() {
  if [[ -n "${gateway_pid:-}" ]]; then kill "$gateway_pid" 2>/dev/null || true; wait "$gateway_pid" || true; fi
  if [[ -n "${app_pid:-}" ]]; then kill "$app_pid" 2>/dev/null || true; wait "$app_pid" || true; fi
  "$portless_bin" proxy stop >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
go build -o "$tmp/gateway-bin" ./cmd/portless-gateway
cat > "$tmp/app.cjs" <<'JS'
require('node:http').createServer((req, res) => res.end('portless-gateway ' + req.url))
  .listen(Number(process.env.PORT), '127.0.0.1')
JS
"$portless_bin" run --name demo --no-worktree --no-stdin node "$tmp/app.cjs" > "$tmp/app.log" 2>&1 &
app_pid=$!
"$tmp/gateway-bin" serve --listen 127.0.0.1:27777 --title "Development gateway" --refresh 100ms --portless "$portless_bin" > "$tmp/gateway.log" 2>&1 &
gateway_pid=$!
for ((i=0;i<100;i++)); do
  if [[ "$(curl -fsS --max-time 2 'http://127.0.0.1:27777/demo/check?q=test' 2>/dev/null)" == 'portless-gateway /check?q=test' ]]; then
    curl -fsS http://127.0.0.1:27777/_gw/api/routes | grep -q '"Name":"demo"'
    if [[ -n "${PGW_SCREENSHOTS:-}" ]]; then
      mkdir -p "$PGW_SCREENSHOTS"
      browser_args=()
      if [[ -n "${PGW_PLAYWRIGHT_CHANNEL:-}" ]]; then browser_args=(--channel "$PGW_PLAYWRIGHT_CHANNEL"); fi
      for theme in light dark; do
        for width in 375 1280; do
          playwright screenshot ${browser_args[@]+"${browser_args[@]}"} --color-scheme "$theme" --viewport-size "$width,720" http://127.0.0.1:27777/ "$PGW_SCREENSHOTS/$theme-$width.png"
        done
      done
    fi
    exit 0
  fi
  sleep 0.1
done
cat "$tmp/app.log" "$tmp/gateway.log" >&2
exit 1
