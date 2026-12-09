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