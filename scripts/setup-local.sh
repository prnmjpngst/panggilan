#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
BACKEND_DIR="$ROOT_DIR/backend"

log() { printf '[setup] %s\n' "$*"; }
fail() { printf '[setup] ERROR: %s\n' "$*" >&2; exit 1; }

IS_TERMUX=0
if [ -n "${PREFIX:-}" ] && [ -d "${PREFIX:-}" ] && [ -x "${PREFIX:-}/bin/pkg" ]; then
  IS_TERMUX=1
fi
ARCH="$(uname -m 2>/dev/null || echo x86_64)"
case "$ARCH" in
  x86_64|amd64) GOARCH_NAME="amd64" ;;
  aarch64|arm64) GOARCH_NAME="arm64" ;;
  *) GOARCH_NAME="$ARCH" ;;
esac
PREBUILT_BIN="$BACKEND_DIR/prebuilt/linux-$GOARCH_NAME/panggilan-backend"

if [ "$IS_TERMUX" != "1" ] && [ -x "$PREBUILT_BIN" ]; then
  log "Memakai binary Go prebuilt: $PREBUILT_BIN"
  cp "$PREBUILT_BIN" "$BACKEND_DIR/panggilan-backend"
  chmod +x "$BACKEND_DIR/panggilan-backend"
else
  if ! command -v go >/dev/null 2>&1; then
    if [ "$IS_TERMUX" = "1" ]; then
      log "Menginstal Go di Termux..."
      pkg update -y || true
      pkg install -y golang
    elif command -v apt-get >/dev/null 2>&1; then
      log "Menginstal Go via apt..."
      if [ "$(id -u)" = "0" ]; then
        apt-get update -y
        apt-get install -y golang-go ca-certificates
      elif command -v sudo >/dev/null 2>&1; then
        sudo apt-get update -y
        sudo apt-get install -y golang-go ca-certificates
      else
        fail "Go belum terpasang dan sudo tidak tersedia. Install Go 1.22+ secara manual."
      fi
    elif command -v apk >/dev/null 2>&1; then
      log "Menginstal Go via apk..."
      apk add --no-cache go ca-certificates
    elif command -v dnf >/dev/null 2>&1; then
      log "Menginstal Go via dnf..."
      dnf install -y golang ca-certificates
    else
      fail "Go tidak ditemukan. Install Go 1.22+ lalu jalankan script ini lagi."
    fi
  fi

  command -v go >/dev/null 2>&1 || fail "go masih tidak ditemukan setelah instalasi."
  log "Go $(go version | awk '{print $3}')"
  GO_VER="$(go version | awk '{print $3}' | sed 's/^go//')"
  GO_MAJOR="$(echo "$GO_VER" | cut -d. -f1)"
  GO_MINOR="$(echo "$GO_VER" | cut -d. -f2)"
  if [ "${GO_MAJOR:-0}" -lt 1 ] || { [ "${GO_MAJOR:-0}" -eq 1 ] && [ "${GO_MINOR:-0}" -lt 22 ]; }; then
    fail "Backend Go membutuhkan Go 1.22+ (terdeteksi: $GO_VER). Upgrade Go terlebih dahulu."
  fi

  cd "$BACKEND_DIR"
  log "Membangun backend Go dari source..."
  go build -o panggilan-backend .
fi
cd "$BACKEND_DIR"
log "Binary siap: $BACKEND_DIR/panggilan-backend"

if [ "$IS_TERMUX" != "1" ] && ! command -v mpv >/dev/null 2>&1 && command -v apt-get >/dev/null 2>&1; then
  log "Menginstal mpv untuk server audio..."
  if [ "$(id -u)" = "0" ]; then
    apt-get update -y >/dev/null 2>&1 || true
    apt-get install -y mpv >/dev/null 2>&1 || log "PERINGATAN: gagal menginstal mpv; jalankan: sudo apt install -y mpv"
  elif command -v sudo >/dev/null 2>&1; then
    sudo apt-get update -y >/dev/null 2>&1 || true
    sudo apt-get install -y mpv >/dev/null 2>&1 || log "PERINGATAN: gagal menginstal mpv; jalankan: sudo apt install -y mpv"
  else
    log "PERINGATAN: mpv belum terpasang dan sudo tidak tersedia; install mpv manual."
  fi
fi
if command -v mpv >/dev/null 2>&1; then
  log "mpv siap: $(command -v mpv)"
else
  log "PERINGATAN: mpv tidak ditemukan. Server audio membutuhkan mpv (apt install -y mpv)."
fi

if [ ! -f .env ]; then
  cp .env.example .env
  # Selaraskan API key dengan default dev yang dipakai halaman web/display.
  if grep -q '^API_KEY=change-me-in-production' .env; then
    sed -i.bak 's/^API_KEY=.*/API_KEY=panggilan-dev-key-2026-change-me/' .env
    rm -f .env.bak
  fi
  chmod 600 .env 2>/dev/null || true
  log ".env dibuat dari .env.example (default: SHEET_SOURCE=google_sheets)."
else
  log ".env sudah ada; tidak ditimpa."
fi

if grep -q '^SHEET_SOURCE=google_sheets' .env 2>/dev/null; then
  CRED_PATH="$(grep '^GOOGLE_APPLICATION_CREDENTIALS=' .env | head -1 | cut -d= -f2- | tr -d '"' | tr -d "'")"
  SHEET_ID_VAL="$(grep '^SHEET_ID=' .env | head -1 | cut -d= -f2- | tr -d '"' | tr -d "'")"
  if [ -z "$CRED_PATH" ] || [ ! -f "$CRED_PATH" ]; then
    log "PERINGATAN: GOOGLE_APPLICATION_CREDENTIALS belum menunjuk file JSON yang ada ($CRED_PATH)."
  fi
  if [ -z "$SHEET_ID_VAL" ]; then
    log "PERINGATAN: SHEET_ID masih kosong. Isi Spreadsheet ID dan share sheet ke service account sebagai Viewer."
  fi
fi

mkdir -p data
if [ ! -f data/pemanggilan.db ] && [ ! -f data/pemanggilan.json ]; then
  log "PERINGATAN: data/pemanggilan.db dan snapshot JSON belum ada. Data bisa diisi lewat pull Sheet atau copy snapshot ke backend/data/pemanggilan.json untuk import awal."
fi

if [ "$IS_TERMUX" = "1" ]; then
  log "Jalankan 'termux-wake-lock' sebelum server berjalan agar tidak dibunuh Android."
fi

log "Instalasi selesai."
log "Jalankan backend: cd backend && ./panggilan-backend"
log "Operator: http://127.0.0.1:8050/  |  Display: http://127.0.0.1:8050/display.html"
if [ "$IS_TERMUX" != "1" ] && command -v apt-get >/dev/null 2>&1; then
  log "Untuk Ubuntu Server sebagai host TV (X11 + Chrome kiosk + backend service), jalankan: sudo bash scripts/setup-ubuntu-kiosk.sh"
fi
