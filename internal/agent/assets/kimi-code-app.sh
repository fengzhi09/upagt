#!/usr/bin/env bash
# 点击图标启动 Kimi Code 本地 Web UI，用 Chrome 应用窗口呈现
# 复用已保存的实例；未运行则后台拉起服务并解析带 token 的 URL
set -uo pipefail

STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/kimi-code-app"
mkdir -p "$STATE_DIR"
chmod 700 "$STATE_DIR"
URL_FILE="$STATE_DIR/url"
LOG_FILE="$STATE_DIR/server.log"
if [[ -e "$URL_FILE" ]]; then chmod 600 "$URL_FILE"; fi
if [[ -e "$LOG_FILE" ]]; then chmod 600 "$LOG_FILE"; fi
PORT=58660
APP_CLASS="KimiCode"

port_alive() {
  ss -ltn 2>/dev/null | grep -q "127\.0\.0\.1:$1 "
}

open_app() {
  if command -v google-chrome >/dev/null 2>&1; then
    mkdir -p "$STATE_DIR/chrome-profile"
    chmod 700 "$STATE_DIR/chrome-profile"
    google-chrome --app="$1" --class="$APP_CLASS" \
      --user-data-dir="$STATE_DIR/chrome-profile" \
      --no-first-run --no-default-browser-check >/dev/null 2>&1 &
  else
    xdg-open "$1" >/dev/null 2>&1 &
  fi
}

notify() {
  notify-send "Kimi Code" "$1" 2>/dev/null || echo "$1" >&2
}

# 1) 已有实例可直接复用
if [[ -s "$URL_FILE" ]]; then
  saved_url=$(cat "$URL_FILE")
  saved_port=$(printf '%s' "$saved_url" | sed -nE 's#^https?://[^:/]+:([0-9]+).*#\1#p')
  if [[ -n "$saved_port" ]] && port_alive "$saved_port"; then
    open_app "$saved_url"
    exit 0
  fi
fi

# 2) 启动新实例（--no-open 抑制默认浏览器，端口占用时 kimi 会自动换号）
: >"$LOG_FILE"
chmod 600 "$LOG_FILE"
nohup kimi web --no-open --port "$PORT" --log-level info --web-title "Kimi Code" \
  >>"$LOG_FILE" 2>&1 &
disown 2>/dev/null || true

url=""
for _ in $(seq 1 60); do
  url=$(grep -m1 -oE 'http://127\.0\.0\.1:[0-9]+/#token=[A-Za-z0-9._-]+' "$LOG_FILE" 2>/dev/null)
  [[ -n "${url:-}" ]] && break
  sleep 0.5
done

if [[ -z "${url:-}" ]]; then
  notify "服务启动失败，请查看日志：$LOG_FILE"
  exit 1
fi

printf '%s\n' "$url" >"$URL_FILE"
chmod 600 "$URL_FILE"
open_app "$url"
