#!/usr/bin/env bash
set -u

URL="${PEMANGGILAN_DISPLAY_URL:-http://localhost:8050/display.html}"
HEALTH_URL="${PEMANGGILAN_HEALTH_URL:-http://127.0.0.1:8050/health}"

# Basic X11 session hygiene.
xset s off -dpms s noblank >/dev/null 2>&1 || true
unclutter -idle 0.1 -root >/dev/null 2>&1 &
openbox --sm-disable >/dev/null 2>&1 &
sleep 1

# Start PulseAudio when present (Ubuntu Server minimal may not run it yet).
if command -v pulseaudio >/dev/null 2>&1; then
  pulseaudio --start >/dev/null 2>&1 || true
fi

# Wait for the backend, up to 90 seconds.
for _ in $(seq 1 90); do
  if curl -fsS --max-time 2 "$HEALTH_URL" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

CHROME_BIN="$(command -v google-chrome || true)"
if [ -z "$CHROME_BIN" ] && [ -x /usr/bin/google-chrome ]; then
  CHROME_BIN=/usr/bin/google-chrome
fi
if [ -z "$CHROME_BIN" ]; then
  echo "panggilan-kiosk: google-chrome tidak ditemukan" >&2
  exit 1
fi

exec "$CHROME_BIN" \
  --kiosk \
  --incognito \
  --autoplay-policy=no-user-gesture-required \
  --no-first-run \
  --no-default-browser-check \
  --disable-session-crashed-bubble \
  --disable-infobars \
  --disable-features=Translate \
  --password-store=basic \
  --disable-dev-shm-usage \
  --app="$URL"
