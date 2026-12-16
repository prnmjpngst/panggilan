# Pemanggilan

Android front-end + backend for playing vehicle inspection announcements over loudspeaker.

## Parts
- `backend/` Node/Express service (port 8050), exposed at https://prnmjpngst.pw/pemanggilan
- `android/` Native Android app (Kotlin + Compose)
- `apps-script/poll.gs` Google Sheets poller

## Backend run
```
cd backend
cp .env.example .env  # edit API_KEY
npm install
npm start
```

## Android build
GitHub Actions builds debug APK on push. Or locally with Gradle 8.9:
```
cd android
gradle assembleDebug
```

## Apps Script
Paste `apps-script/poll.gs` into the sheet's Apps Script, set triggers (onEdit + every minute).

## Evaluation form
`backend/web/evaluasi.html` lets a Penguji fill test results and save them back to
the sheet. Deploy the same Apps Script as a Web App (Execute as: Me, Who has
access: Anyone) and set `SHEET_WEBAPP_URL` in `backend/.env`. Without it the form
still saves to the backend but reports "belum tersinkron". Check the connection
with `GET /api/sheet/ping` (header `X-API-Key`).

## API key
Sample key in repo: `panggilan-dev-key-2026-change-me`. Change for production in backend `.env`, Apps Script, and app Config.

## Setup dependencies (local / Termux)
Run one of the setup scripts from the repository root:

```bash
# Termux / Linux (installs Node.js if missing, npm install, creates backend/.env)
bash scripts/setup-local.sh
```

```powershell
# Windows PowerShell
powershell -ExecutionPolicy Bypass -File scripts\setup-local.ps1
```

The script creates `backend/.env` from `.env.example` only when it does not exist, installs backend dependencies, and prints the next commands. Test data is gitignored; copy a snapshot to `backend/data/pemanggilan.json` or configure `SHEET_SOURCE` in `.env`. On Termux run `termux-wake-lock` before starting the server.

## Windows C# WPF player
`player-windows/` is a lightweight native Windows player (.NET Framework 4.8 WPF) for the TV display. It replaces the Chrome display player; backend and web operator stay the same.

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

Build:
```powershell
# From repo root (requires .NET SDK 8; builds net48 exe on Windows or Linux with EnableWindowsTargeting)
dotnet build player-windows/PemanggilanPlayer.csproj -c Release
```
Output is in `player-windows/bin/Release/net48/`. Run `PemanggilanPlayer.exe`; copy `player.config.example.json` to `player.config.json` next to the exe if you need to change BaseUrl/ApiKey/DeviceName/Monitor. When using the C# player, set `AUTO_OPEN_DISPLAY=0` in `backend/.env` so Chrome is not opened too.

## Ubuntu Server host (fresh install, no display server)
The C# WPF player is Windows-only. On Ubuntu, the host uses the Express backend + `display.html` in Chrome kiosk on the TV's HDMI output.

On a fresh Ubuntu Server:

```bash
# 1) from the repo folder, as a normal user: Node/npm + backend deps + backend/.env
bash scripts/setup-local.sh

# 2) install minimal X11 display server + Chrome kiosk + backend service (needs sudo)
sudo bash scripts/setup-ubuntu-kiosk.sh
# optional: sudo KIOSK_USER=ubuntu bash scripts/setup-ubuntu-kiosk.sh

# 3) reboot to start the kiosk on tty1
sudo reboot
```

`setup-ubuntu-kiosk.sh` installs `xserver-xorg`, `xinit`, `openbox`, `unclutter`, `x11-xserver-utils`, `nodejs/npm`, ALSA/PulseAudio, and Google Chrome `.deb`; installs backend dependencies + `.env`; creates `panggilan-backend.service`; enables tty1 autologin and a `.profile` block that starts `/usr/local/bin/panggilan-kiosk.sh` via `startx`. The kiosk script waits for `http://127.0.0.1:8050/health`, disables blanking, launches Chrome kiosk on `http://localhost:8050/display.html` with autoplay allowed.

Notes:
- TV must be connected by HDMI and visible to the server; check `xrandr`/Xorg logs if the display is not detected.
- With multiple outputs, make the TV the primary X output (for example with `xrandr --output HDMI-1 --primary` in the kiosk script).
- Ubuntu audio uses ALSA/PulseAudio; use `pactl set-default-sink ...` / `pactl list short sinks` to select outputs. Multi-device mixing can be done with PulseAudio `module-combine-sink` or PipeWire when needed.
- Set `AUTO_OPEN_DISPLAY=0` in `backend/.env` when using kiosk autostart so the backend does not try to open another browser.
- Controls: `systemctl status panggilan-backend`, `journalctl -u panggilan-backend -f`.

## Local network (PC server + TV display)
The backend also serves the TV display page and audio clips, so one Windows PC can act as server + player:

- Operator web: `http://<PC-IP>:8050/` (Penguji / Petugas Loket)
- TV display: `http://localhost:8050/display.html`
- Kiosk launch: Chrome with `--kiosk --autoplay-policy=no-user-gesture-required --app=http://localhost:8050/display.html` on the TV's HDMI display.
- The display registers itself as a device, polls vehicles/commands, scrolls the active table, shows one overlay for the whole audio playback, and never auto-plays announcements.
- On Windows, `npm start` automatically opens Chrome incognito with `--autoplay-policy=no-user-gesture-required --app=http://localhost:8050/display.html` after the backend listens. Set `AUTO_OPEN_DISPLAY=0` to disable; override Chrome path with `CHROME_PATH` or flags with `DISPLAY_CHROME_ARGS`.
- If you open the display in normal Chrome/Edge instead of kiosk mode, click **Aktifkan Suara** once so the browser allows audio playback; alternatively launch Chrome with `--autoplay-policy=no-user-gesture-required`.

### Backend config (`backend/.env`)
Sample values are in `backend/.env.example`. The backend loads `backend/.env` on startup.

- `API_KEY` — shared by backend, web pages, and display page.
- `HOST=0.0.0.0` — listen on all LAN interfaces (default `127.0.0.1` when unset; use `127.0.0.1` behind a local reverse proxy).
- `VISIBLE_DELAY_MS=10000` — new or changed `HASIL UJI` rows stay hidden for 10s before entering the list.
- `SHEET_SOURCE=apps_script` — interim pull through Apps Script Web App `doGet`.
  - `SHEET_PULL_URL`, `SHEET_PULL_TOKEN`
  - Deploy `poll.gs` as Web App (Execute as Me, Anyone), set Script Property `PULL_TOKEN` to the same value as `SHEET_PULL_TOKEN`.
- `SHEET_SOURCE=google_sheets` — final mode through Google Sheets API.
  - Share the sheet with the service account email as Viewer.
  - `GOOGLE_APPLICATION_CREDENTIALS=/path/to/service-account.json`, `SHEET_ID=...`, `SHEET_NAME=IDENTIFIKASI`.
- `SHEET_PULL_INTERVAL_MS=15000` — pull interval.

### Sheet pull status
`GET /api/meta` returns `sync` status (`lastAttemptAt`, `lastSuccessAt`, `lastError`). The operator web shows a sync warning when the pull is failing or stale; the TV display does not show sync warnings.

### Audio routing
For loudspeaker output, route Windows audio to the mixer/amplifier. To also send audio to HDMI TV, use VoiceMeeter or Windows audio routing; if both outputs play together, check latency/echo.