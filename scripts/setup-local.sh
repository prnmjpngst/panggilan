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

if ! command -v node >/dev/null 2>&1 || ! command -v npm >/dev/null 2>&1; then
  if [ "$IS_TERMUX" = "1" ]; then
    log "Menginstal Node.js LTS di Termux..."
    pkg update -y || true
    pkg install -y nodejs-lts || pkg install -y nodejs
  elif command -v apt-get >/dev/null 2>&1; then
    log "Menginstal Node.js + npm via apt..."
    if [ "$(id -u)" = "0" ]; then
      apt-get update -y
      apt-get install -y nodejs npm
    elif command -v sudo >/dev/null 2>&1; then
      sudo apt-get update -y
      sudo apt-get install -y nodejs npm
    else
      fail "Node.js belum terpasang dan sudo tidak tersedia. Install Node.js 20+ secara manual."
    fi
  elif command -v apk >/dev/null 2>&1; then
    log "Menginstal Node.js + npm via apk..."
    apk add --no-cache nodejs npm
  elif command -v dnf >/dev/null 2>&1; then
    log "Menginstal Node.js + npm via dnf..."
    dnf install -y nodejs npm
  else
    fail "Node.js/npm tidak ditemukan. Install Node.js 20+ lalu jalankan script ini lagi."
  fi
fi

command -v node >/dev/null 2>&1 || fail "node masih tidak ditemukan setelah instalasi."
command -v npm >/dev/null 2>&1 || fail "npm masih tidak ditemukan setelah instalasi."
log "Node.js $(node -v), npm $(npm -v)"

NODE_MAJOR="$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)"
if [ "$NODE_MAJOR" -lt 20 ]; then
  log "PERINGATAN: Node.js $(node -v) terdeteksi; disarankan Node.js 20 atau lebih baru."
fi

cd "$BACKEND_DIR"
log "Menginstal dependensi backend..."
if [ -f package-lock.json ]; then
  npm ci --omit=dev --no-audit --no-fund || npm install --omit=dev --no-audit --no-fund
else
  npm install --omit=dev --no-audit --no-fund
fi

if [ ! -f .env ]; then
  cp .env.example .env
  # Selaraskan API key dengan default dev yang dipakai halaman web/display.
  if grep -q '^API_KEY=change-me-in-production' .env; then
    sed -i.bak 's/^API_KEY=.*/API_KEY=panggilan-dev-key-2026-change-me/' .env
    rm -f .env.bak
  fi
  log ".env dibuat dari .env.example. Edit bagian SHEET_SOURCE/SHEET_PULL_URL atau kredensial Google sesuai kebutuhan."
else
  log ".env sudah ada; tidak ditimpa."
fi

mkdir -p data
if [ ! -f data/pemanggilan.json ]; then
  log "PERINGATAN: data/pemanggilan.json belum ada. Copy snapshot data ke backend/data/pemanggilan.json atau aktifkan SHEET_SOURCE di .env."
fi

if [ "$IS_TERMUX" = "1" ]; then
  log "Jalankan 'termux-wake-lock' sebelum server berjalan agar tidak dibunuh Android."
fi

log "Instalasi selesai."
log "Jalankan backend: cd backend && npm start"
log "Operator: http://127.0.0.1:8050/  |  Display: http://127.0.0.1:8050/display.html"
if [ "$IS_TERMUX" != "1" ] && command -v apt-get >/dev/null 2>&1; then
  log "Untuk Ubuntu Server sebagai host TV (X11 + Chrome kiosk + backend service), jalankan: sudo bash scripts/setup-ubuntu-kiosk.sh"
fi
