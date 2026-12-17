# Pemanggilan

Aplikasi pengumuman hasil pemeriksaan kendaraan lewat loudspeaker: backend Go + SQLite, web operator, web display/TV, dan player Windows C# WPF.

## Parts
- `backend/` — Go HTTP service + SQLite (`port 8050`), static web + audio/branding assets (embedded in the Go binary), sheet pull (Apps Script / Google Sheets API).
- `backend/web/` — operator web (`index.html`, `queue.html`), web display (`display.html`), audio clips, branding logos.
- `player-windows/` — native Windows WPF player (.NET Framework 4.8), auto fullscreen on extended monitor, NAudio multi-output.
- `apps-script/poll.gs` — Google Apps Script `doGet` pull endpoint (and legacy evaluation `doPost`).
- `android/` — legacy Android app source (no longer the main player).
- `backend/src/` + `backend/package.json` — legacy Node/Express implementation kept for reference.

## Backend run (Go)
Prebuilt Go binaries are included in the repo:

```text
backend/prebuilt/windows-amd64/panggilan-backend.exe
backend/prebuilt/linux-amd64/panggilan-backend
```

`scripts/setup-local.sh` / `setup-local.ps1` / `setup-ubuntu-kiosk.sh` use the prebuilt binary automatically when present, so Go is **not** required on the target machine. Go 1.22+ is only needed when rebuilding from source.

```bash
cd backend
cp .env.example .env  # edit API_KEY / SHEET_SOURCE if needed
./panggilan-backend
```

On Windows:

```powershell
cd backend
Copy-Item .env.example .env
.\panggilan-backend.exe
```

- Default listen: `HOST=127.0.0.1`, `PORT=8050`; set `HOST=0.0.0.0` for LAN.
- State is stored in SQLite (`DB_FILE=./data/pemanggilan.db`). On first start, if the DB is new and `DATA_FILE=./data/pemanggilan.json` exists, the legacy JSON snapshot is imported automatically.
- Static web/audio/branding are embedded into the Go binary (`//go:embed web`). Set `WEB_DIR` to serve from disk during development.
- Operator: `http://localhost:8050/` · Display: `http://localhost:8050/display.html`.
- API prefix support: `/api/...` and `/pemanggilan/api/...` both work.

## Setup dependencies (local / Termux / Ubuntu)
```bash
# Linux / Termux: installs Go if missing, builds backend, creates backend/.env
bash scripts/setup-local.sh
```

```powershell
# Windows PowerShell (builds panggilan-backend.exe)
powershell -ExecutionPolicy Bypass -File scripts\setup-local.ps1
```

`setup-local.sh` requires Go 1.22+ (Ubuntu 24.04 apt `golang-go` works). It creates `backend/.env` from `.env.example` only when missing, builds `backend/panggilan-backend`, and prints the next commands. On Termux run `termux-wake-lock` before starting the server.

## Ubuntu Server host (fresh install, no display server)
The C# WPF player is Windows-only. On Ubuntu, the host uses the Go backend + `display.html` in Chrome kiosk on the TV HDMI output.

On a fresh Ubuntu Server:

```bash
# 1) from the repo folder, as a normal user: Go + build binary + backend/.env
bash scripts/setup-local.sh

# 2) install minimal X11 display server + Chrome kiosk + Go backend systemd service
sudo bash scripts/setup-ubuntu-kiosk.sh
# optional: sudo KIOSK_USER=ubuntu bash scripts/setup-ubuntu-kiosk.sh

# 3) reboot to start kiosk on tty1
sudo reboot
```

`setup-ubuntu-kiosk.sh` installs `xserver-xorg`, `xinit`, `openbox`, `unclutter`, `x11-xserver-utils`, `golang-go`, ALSA/PulseAudio, and Google Chrome `.deb`; builds the Go backend; creates `.env`; creates `panggilan-backend.service`; enables tty1 autologin and a `.profile` block that starts `/usr/local/bin/panggilan-kiosk.sh` via `startx`. The kiosk script waits for `http://127.0.0.1:8050/health`, disables blanking, launches Chrome kiosk on `http://localhost:8050/display.html` with autoplay allowed.

Notes:
- TV must be connected by HDMI and visible to the server; check `xrandr`/Xorg logs if the display is not detected.
- With multiple outputs, make the TV the primary X output (for example `xrandr --output HDMI-1 --primary` in the kiosk script).
- Ubuntu audio uses ALSA/PulseAudio; use `pactl list short sinks` and `pactl set-default-sink ...`.
- Controls: `systemctl status panggilan-backend`, `journalctl -u panggilan-backend -f`.

## Windows C# WPF player
`player-windows/` is a lightweight native Windows player (.NET Framework 4.8 WPF) for the TV display. Backend and web operator stay the same (Go backend on the Ubuntu/LAN host).

- No Electron/Chrome/WebView2; output is `PemanggilanPlayer.exe` (~57 KB) + DLLs + bundled `audio/` and `branding/` (~6.5 MB total).
- Automatically fullscreen on the extended monitor (`Monitor` config: `auto` = non-primary, `primary`, `0`, `1`, or a device name like `DISPLAY2`).
- Fixed 10vh header with Pemkab Lumajang logo (left), "Informasi Hasil Pemeriksaan" (center), Dishub logo (right).
- Table columns: No, Nomor Kendaraan, Jenis Kendaraan, Hasil Uji; list rows are 200% size.
- Audio uses NAudio/WASAPI and can play announcements to multiple selected output devices; system/other app audio stays on the Windows default output. Configure `AudioOutputs` in `player.config.json` with Windows playback device friendly-name substrings, for example:
  ```json
  "AudioOutputs": ["Bluetooth Speaker 1", "Bluetooth Speaker 2", "LG TV"]
  ```
  Empty `AudioOutputs` uses the Windows default playback device. The player logs active devices in `%LOCALAPPDATA%\PemanggilanPlayer\player.log` (`audio: available=[...]`).
- Scroll table down/up with 5s bottom dwell; overlay for plate + destination; supports `mulai-uji` and `indonesia-raya`.
- Device ID and processed IDs are stored in `%LOCALAPPDATA%\PemanggilanPlayer\state.json`; log in `player.log`.

Prebuilt WPF (.NET Framework 4.8) player is included:

```text
player-windows/prebuilt/net48/PemanggilanPlayer.exe
```

The folder includes all required DLLs, `audio/` and `branding/` (~6.5 MB total). To run it you only need Windows 10/11 with .NET Framework 4.8 (already built in); no .NET SDK or Go is required. Copy `player.config.example.json` to `player.config.json` next to the exe if you need to change BaseUrl/ApiKey/DeviceName/Monitor/AudioOutputs.

Rebuild from source only if you change the C# code (requires .NET SDK 8; builds net48 exe on Windows or Linux with EnableWindowsTargeting):
```powershell
dotnet build player-windows/PemanggilanPlayer.csproj -c Release
```
Output is in `player-windows/bin/Release/net48/`.

## Server audio + viewer-only display
To keep announcement audio on the Ubuntu server speaker/amplifier while another computer/TV shows only visuals:

- Set `SERVER_AUDIO=1` in `backend/.env` (default in `.env.example`). The Go backend runs a server audio worker using `mpv` and registers as device `Server Audio` (`server-audio`).
- Playback state is exposed at `GET /api/playback` (`active`, `kind`, `single`, `plate`, `destination`, `kicker`, `title`, `startedAt`).
- On the display-only computer open Chrome kiosk:
  ```text
  http://<UBUNTU-IP>:8050/display.html?mode=viewer&name=TV%20Display
  ```
  Viewer mode does not play audio, does not register a device, and does not claim/confirm announcements; it shows the scrolling table and the overlay from `/api/playback`.
- Operator **Panggil** / test commands target `Server Audio` (or **Semua**). With `SERVER_AUDIO=1`, do not also run a Windows/WPF player for the same announcements; set `SERVER_AUDIO=0` to use device players instead.
- Server audio uses `MPV_PATH` (default `mpv`) and optional `MPV_AUDIO_DEVICE` (passed as `--audio-device=...`); `AUDIO_REPEAT_COUNT` / `AUDIO_REPEAT_DELAY_MS` default 2 and 5000ms.

## Web display / local network
- Operator web: `http://<HOST-IP>:8050/` (Penguji / Petugas Loket)
- TV display: `http://localhost:8050/display.html` (device player mode) or `?mode=viewer` for visual-only display
- Kiosk launch: Chrome with `--kiosk --autoplay-policy=no-user-gesture-required --app=http://localhost:8050/display.html` on the TV HDMI display.
- The display registers itself as a device, polls vehicles/commands, scrolls the active table, shows one overlay for the whole audio playback, and never auto-plays announcements.
- If you open the display in normal Chrome/Edge instead of kiosk mode, click **Aktifkan Suara** once so the browser allows audio playback.

### Backend config (`backend/.env`)
Sample values are in `backend/.env.example`. The Go backend loads `.env` from the working directory / executable directory (existing process env wins).

- `API_KEY` — shared by backend, web pages, and display page.
- `HOST=0.0.0.0` — listen on all LAN interfaces (default `127.0.0.1` when unset).
- `DB_FILE=./data/pemanggilan.db` — SQLite database file.
- `DATA_FILE=./data/pemanggilan.json` — legacy JSON snapshot imported when DB is new.
- `VISIBLE_DELAY_MS=10000` — new or changed `HASIL UJI` rows stay hidden for 10s before entering the list.
- `SHEET_SOURCE=google_sheets` — **default**: pull via Google Sheets API read-only service account. Set `GOOGLE_APPLICATION_CREDENTIALS` (default `/home/aji/.config/panggilan/service-account.json`), `SHEET_ID`, `SHEET_NAME=IDENTIFIKASI`; share the sheet with the service account email as Viewer and enable Google Sheets API.
- `SHEET_SOURCE=apps_script` — optional interim pull through Apps Script Web App `doGet` (`SHEET_PULL_URL`, `SHEET_PULL_TOKEN`; deploy poll.gs as Web App, set Script Property `PULL_TOKEN`).
- `SHEET_SOURCE=none` — disable sheet pull (local snapshot only).
- `SHEET_PULL_INTERVAL_MS=15000` — pull interval.

### Config menu
The operator web **Konfigurasi** modal can choose the Sheet source, set Spreadsheet ID / Sheet name, and upload the service-account JSON key directly (file picker). The backend validates the key JSON, writes it to `GOOGLE_APPLICATION_CREDENTIALS` with mode 0600, updates `.env`, and immediately uses the new settings without restart. `GET /api/config` returns only non-secret config info (path, existence, service account email); private key content is never returned.

### Sheet pull status
`GET /api/meta` returns `sync` status (`lastAttemptAt`, `lastSuccessAt`, `lastError`). The operator web shows a sync warning when the pull is failing or stale; the TV display does not show sync warnings.

## Apps Script
Paste `apps-script/poll.gs` into the sheet's Apps Script, set Script Property `PULL_TOKEN` for the `doGet` pull endpoint, and deploy as Web App (Execute as Me, Anyone). For the interim local backend mode set `SHEET_SOURCE=apps_script`, `SHEET_PULL_URL` = Web App URL, `SHEET_PULL_TOKEN` = token.

## API key
Sample key in repo: `panggilan-dev-key-2026-change-me`. Change for production in backend `.env`, Apps Script, and app/web config.
