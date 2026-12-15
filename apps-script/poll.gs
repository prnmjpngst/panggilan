// Paste this into Apps Script (Extensions > Apps Script) bound to your Google Sheet.
// Set triggers: onEdit (installable) and time-driven every 1 minute.
// Deploy as Web App (Execute as: Me, Who has access: Anyone) for the evaluation
// write-back endpoint, then set SHEET_WEBAPP_URL in the backend .env.

const CONFIG = {
  BACKEND_URL: 'https://ann.prnmjpngst.pw',
  API_KEY: 'panggilan-dev-key-2026-change-me',
  SHEET_NAME: 'IDENTIFIKASI',
  KEY_COLUMN: 'NOMOR UJI',
  // Only these columns may be written back from the evaluation form.
  EDITABLE_COLUMNS: [
    'PRA UJI', 'PIT LIFT',
    'EFISIENSI', 'PENYIMPANGAN S1', 'PENYIMPANGAN S2', 'PENYIMPANGAN S3',
    'EFISISENSI REM PARKIR', 'SIDE SLIP',
    'S1 KANAN', 'S1 KIRI', 'S2 KANAN', 'S2 KIRI', 'S3 KANAN', 'S3 KIRI',
    'HANDBRAKE KA', 'HANDBRAKE KI',
    'LAMPU KANAN', 'LAMPU KIRI', 'KEGELAPAN KACA',
    'OPASITAS', 'CO', 'HC (ppm)', 'BAHAN BAKAR',
    'SPEED', 'SOUND LEVEL',
    'CATATAN TEKNIS', 'CATATAN LAIN', 'PENYERAHAN',
    'TANDA 1', 'TANDA 2', 'WAKTU', 'HASIL UJI',
  ],
};

function readSheetPayload_() {
  const sheet = getSheet_();
  const values = sheet.getDataRange().getValues();
  if (!values.length) return { headers: [], rows: [], keyColumn: CONFIG.KEY_COLUMN };
  const headers = values[0].map(h => String(h).trim());
  const rows = values.slice(1).map(r => {
    const obj = {};
    headers.forEach((h, i) => { obj[h] = r[i]; });
    return obj;
  }).filter(r => Object.values(r).some(v => v !== '' && v != null));
  return { headers: headers, rows: rows, keyColumn: CONFIG.KEY_COLUMN };
}

// GET endpoint for local backend pull (deploy as Web App: Execute as Me, Anyone).
// Set the Script Property PULL_TOKEN, then set SHEET_PULL_URL + SHEET_PULL_TOKEN in backend/.env.
function doGet(e) {
  try {
    const expected = PropertiesService.getScriptProperties().getProperty('PULL_TOKEN') || '';
    const token = (e && e.parameter && e.parameter.token) || '';
    if (!expected || token !== expected) {
      return jsonResponse_({ ok: false, error: 'unauthorized' });
    }
    return jsonResponse_(Object.assign({ ok: true }, readSheetPayload_()));
  } catch (err) {
    return jsonResponse_({ ok: false, error: String(err) });
  }
}

// Legacy push to the public backend (kept for the old deployment path).
function poll() {
  const payload = JSON.stringify(readSheetPayload_());
  const res = UrlFetchApp.fetch(CONFIG.BACKEND_URL + '/api/ingest', {
    method: 'post',
    contentType: 'application/json',
    headers: { 'X-API-Key': CONFIG.API_KEY, 'User-Agent': 'Mozilla/5.0 (compatible; Google-Apps-Script)' },
    payload: payload,
    muteHttpExceptions: true,
  });
  Logger.log(res.getResponseCode() + ' ' + res.getContentText());
}

function onEdit(e) { poll(); }

// ===== Evaluation write-back (Web App) =====

function doPost(e) {
  const lock = LockService.getScriptLock();
  try {
    lock.waitLock(20000);
    const body = JSON.parse((e && e.postData && e.postData.contents) || '{}');
    if (CONFIG.API_KEY && String(body.apiKey || e.parameter.key || '') !== CONFIG.API_KEY) {
      return jsonResponse_({ ok: false, error: 'unauthorized' });
    }
    const action = body.action || 'saveEvaluation';
    if (action === 'ping') {
      const sheet = getSheet_();
      return jsonResponse_({ ok: true, sheet: sheet.getName(), rows: Math.max(0, sheet.getLastRow() - 1) });
    }
    if (action !== 'saveEvaluation') {
      return jsonResponse_({ ok: false, error: 'unknown action: ' + action });
    }
    return saveEvaluation_(body);
  } catch (err) {
    return jsonResponse_({ ok: false, error: String(err) });
  } finally {
    try { lock.releaseLock(); } catch (_) {}
  }
}

function saveEvaluation_(body) {
  const key = String(body.key || '').trim();
  if (!key) return jsonResponse_({ ok: false, error: 'key required' });
  const values = body.values && typeof body.values === 'object' ? body.values : null;
  if (!values) return jsonResponse_({ ok: false, error: 'values required' });

  const sheet = getSheet_();
  const data = sheet.getDataRange().getValues();
  const headers = data[0].map(h => String(h).trim());
  const keyCol = headers.indexOf(CONFIG.KEY_COLUMN);
  if (keyCol === -1) return jsonResponse_({ ok: false, error: 'key column not found: ' + CONFIG.KEY_COLUMN });

  let rowIndex = -1;
  for (let i = 1; i < data.length; i++) {
    if (String(data[i][keyCol]).trim() === key) { rowIndex = i; break; }
  }
  if (rowIndex === -1) return jsonResponse_({ ok: false, error: 'row not found: ' + key });

  const written = [];
  const skipped = [];
  Object.keys(values).forEach(name => {
    const col = headers.indexOf(String(name).trim());
    if (col === -1 || CONFIG.EDITABLE_COLUMNS.indexOf(headers[col]) === -1) { skipped.push(name); return; }
    let value = values[name];
    if (headers[col] === 'WAKTU' && value === '@now') value = new Date();
    data[rowIndex][col] = value;
    written.push(headers[col]);
  });

  sheet.getRange(rowIndex + 1, 1, 1, headers.length).setValues([data[rowIndex]]);
  SpreadsheetApp.flush();
  return jsonResponse_({ ok: true, key: key, row: rowIndex + 1, written: written, skipped: skipped });
}

function getSheet_() {
  const ss = SpreadsheetApp.getActiveSpreadsheet();
  return ss.getSheetByName(CONFIG.SHEET_NAME) || ss.getActiveSheet();
}

function jsonResponse_(obj) {
  return ContentService.createTextOutput(JSON.stringify(obj)).setMimeType(ContentService.MimeType.JSON);
}
