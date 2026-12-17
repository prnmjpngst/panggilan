#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
BACKEND_DIR="$ROOT_DIR/backend"

log() { printf '[ubuntu-kiosk] %s\n' "$*"; }
fail() { printf '[ubuntu-kiosk] ERROR: %s\n' "$*" >&2; exit 1; }

if [ "$(id -u)" != "0" ]; then
  fail "Jalankan dengan sudo: sudo bash $0"
fi
if ! command -v apt-get >/dev/null 2>&1; then
  fail "Script ini untuk Ubuntu/Debian (apt-get tidak ditemukan)."
fi
if [ ! -f "$BACKEND_DIR/go.mod" ] || [ ! -f "$BACKEND_DIR/main.go" ]; then
  fail "Source Go backend tidak ditemukan di $BACKEND_DIR"
fi

TARGET_USER="${KIOSK_USER:-${SUDO_USER:-}}"
if [ -z "$TARGET_USER" ] || [ "$TARGET_USER" = "root" ]; then
  fail "Jalankan sebagai user biasa dengan sudo, atau set KIOSK_USER=nama_user. Jangan pakai root sebagai kiosk user."
fi
if ! id "$TARGET_USER" >/dev/null 2>&1; then
  fail "User tidak ditemukan: $TARGET_USER"
fi

TARGET_HOME="$(getent passwd "$TARGET_USER" | cut -d: -f6)"
TARGET_GROUP="$(id -gn "$TARGET_USER")"
if [ -z "$TARGET_HOME" ] || [ ! -d "$TARGET_HOME" ]; then
  fail "Home directory user tidak ditemukan: $TARGET_HOME"
fi

export DEBIAN_FRONTEND=noninteractive

log "Target kiosk user: $TARGET_USER ($TARGET_HOME)"
log "Menginstal paket dasar, X11 minimal, Chrome dependencies, dan audio..."
apt-get update -y
apt-get install -y --no-install-recommends \
  curl ca-certificates gnupg fonts-dejavu-core \
  xserver-xorg xserver-xorg-legacy xinit x11-xserver-utils \
  openbox unclutter \
  mpv \
  alsa-utils pulseaudio pulseaudio-utils

# Add the kiosk user to device groups when present.
for grp in video render audio input; do
  if getent group "$grp" >/dev/null 2>&1; then
    usermod -aG "$grp" "$TARGET_USER" || true
  fi
done

# Install Google Chrome if not present (amd64 .deb).
if ! command -v google-chrome >/dev/null 2>&1 && [ ! -x /usr/bin/google-chrome ]; then
  ARCH="$(dpkg --print-architecture)"
  if [ "$ARCH" != "amd64" ]; then
    fail "Google Chrome .deb yang dipakai script ini hanya untuk amd64 (arsitektur: $ARCH)."
  fi
  CHROME_DEB="/tmp/google-chrome-stable_current_amd64.deb"
  log "Mengunduh Google Chrome stable..."
  curl -fsSL -o "$CHROME_DEB" "https://dl.google.com/linux/direct/google-chrome-stable_current_amd64.deb"
  apt-get install -y "$CHROME_DEB"
  rm -f "$CHROME_DEB"
fi
command -v google-chrome >/dev/null 2>&1 || [ -x /usr/bin/google-chrome ] || fail "google-chrome tidak ditemukan setelah instalasi."

# Use prebuilt Go backend when available, otherwise build from source.
BACKEND_Q="$(printf '%q' "$BACKEND_DIR")"
ARCH="$(dpkg --print-architecture)"
PREBUILT_BIN="$BACKEND_DIR/prebuilt/linux-$ARCH/panggilan-backend"
if [ -f "$PREBUILT_BIN" ]; then
  log "Memakai binary Go prebuilt linux-$ARCH..."
  install -m 755 "$PREBUILT_BIN" "$BACKEND_DIR/panggilan-backend"
  chown "$TARGET_USER:$TARGET_GROUP" "$BACKEND_DIR/panggilan-backend"
else
  if ! command -v go >/dev/null 2>&1; then
    log "Go belum ada; menginstal golang-go..."
    apt-get install -y --no-install-recommends golang-go
  fi
  log "Membangun backend Go sebagai $TARGET_USER..."
  runuser -u "$TARGET_USER" -- bash -c "cd $BACKEND_Q && go build -o panggilan-backend ."
fi
runuser -u "$TARGET_USER" -- mkdir -p "$BACKEND_DIR/data"

if [ ! -f "$BACKEND_DIR/.env" ]; then
  log "Membuat backend/.env dari .env.example (default: SHEET_SOURCE=google_sheets)..."
  runuser -u "$TARGET_USER" -- bash -c "cd $BACKEND_Q && cp .env.example .env && if grep -q '^API_KEY=change-me-in-production' .env; then sed -i.bak 's/^API_KEY=.*/API_KEY=panggilan-dev-key-2026-change-me/' .env && rm -f .env.bak; fi && chmod 600 .env"
fi
if [ -f "$BACKEND_DIR/.env" ] && grep -q '^SHEET_SOURCE=google_sheets' "$BACKEND_DIR/.env"; then
  CRED_PATH="$(grep '^GOOGLE_APPLICATION_CREDENTIALS=' "$BACKEND_DIR/.env" | head -1 | cut -d= -f2- | tr -d '"' | tr -d "'")"
  SHEET_ID_VAL="$(grep '^SHEET_ID=' "$BACKEND_DIR/.env" | head -1 | cut -d= -f2- | tr -d '"' | tr -d "'")"
  if [ -z "$CRED_PATH" ] || [ ! -f "$CRED_PATH" ]; then
    log "PERINGATAN: GOOGLE_APPLICATION_CREDENTIALS belum ada ($CRED_PATH). Letakkan service-account.json di path tersebut."
  fi
  if [ -z "$SHEET_ID_VAL" ]; then
    log "PERINGATAN: SHEET_ID masih kosong di backend/.env."
  fi
fi

# Install kiosk session script.
install -m 755 "$SCRIPT_DIR/panggilan-kiosk.sh" /usr/local/bin/panggilan-kiosk.sh

# Backend systemd service.
cat > /etc/systemd/system/panggilan-backend.service <<EOF
[Unit]
Description=Pemanggilan backend (Go, local network)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=$TARGET_USER
Group=$TARGET_GROUP
WorkingDirectory=$BACKEND_DIR
ExecStart=$BACKEND_DIR/panggilan-backend
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now panggilan-backend.service
log "Service backend aktif: panggilan-backend.service"

# Append tty1 kiosk autostart block to the user's .profile.
PROFILE="$TARGET_HOME/.profile"
if ! grep -q "Panggilan TV kiosk" "$PROFILE" 2>/dev/null; then
  if [ -f "$PROFILE" ]; then
    runuser -u "$TARGET_USER" -- cp "$PROFILE" "$PROFILE.bak.$(date +%Y%m%d%H%M%S)" || true
  fi
  BLOCK_FILE="$(mktemp)"
  cat > "$BLOCK_FILE" <<'EOF'

# >>> Panggilan TV kiosk >>>
if [ -z "${DISPLAY:-}" ] && [ "$(tty 2>/dev/null || true)" = "/dev/tty1" ] && [ -x /usr/local/bin/panggilan-kiosk.sh ]; then
  while true; do
    startx /usr/local/bin/panggilan-kiosk.sh -- :0 -nolisten tcp
    sleep 2
  done
fi
# <<< Panggilan TV kiosk <<<
EOF
  runuser -u "$TARGET_USER" -- tee -a "$PROFILE" < "$BLOCK_FILE" >/dev/null
  rm -f "$BLOCK_FILE"
  log "Autostart kiosk ditambahkan ke $PROFILE"
else
  log "Autostart kiosk sudah ada di $PROFILE; tidak ditimpa."
fi

# Configure getty@tty1 autologin for the kiosk user.
AGETTY_BIN="$(command -v agetty || echo /sbin/agetty)"
install -d -m 755 /etc/systemd/system/getty@tty1.service.d
cat > /etc/systemd/system/getty@tty1.service.d/autologin.conf <<EOF
[Service]
ExecStart=
ExecStart=-${AGETTY_BIN} --autologin ${TARGET_USER} --noclear %I \$TERM
EOF
systemctl daemon-reload
systemctl enable getty@tty1.service
log "Autologin tty1 dikonfigurasi untuk $TARGET_USER"

# Enable Xwrapper console access when the file exists / legacy package installed.
if [ -d /etc/X11 ]; then
  if [ -f /etc/X11/Xwrapper.config ]; then
    sed -i 's/^allowed_users=.*/allowed_users=console/' /etc/X11/Xwrapper.config || true
  else
    printf 'allowed_users=console\n' > /etc/X11/Xwrapper.config
  fi
fi

log "Instalasi selesai."
log "Reboot Ubuntu server untuk membuka TV display otomatis di HDMI: sudo reboot"
log "Cek backend: systemctl status panggilan-backend  |  journalctl -u panggilan-backend -f"
log "Operator web dari LAN: http://<IP-UBUNTU>:8050/"
log "Jika perlu ganti URL display, edit /usr/local/bin/panggilan-kiosk.sh (PEMANGGILAN_DISPLAY_URL)."
log "Audio Ubuntu memakai ALSA/PulseAudio; default output dapat diatur dengan 'pactl set-default-sink ...' setelah login/reboot."
