import express from 'express';
import cors from 'cors';
import fs from 'node:fs';
import path from 'node:path';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { startSheetPuller } from './sheet-pull.js';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..');

// Load backend/.env when present (Node 20.12+). Existing process env still wins.
try {
  if (typeof process.loadEnvFile === 'function') {
    process.loadEnvFile(path.resolve(ROOT, '.env'));
  }
} catch (err) {
  if (err && err.code !== 'ENOENT') console.warn('[env] gagal memuat .env:', err.message);
}

function envNumber(name, fallback, min = 0) {
  const raw = process.env[name];
  if (raw === undefined || raw === '') return fallback;
  const n = Number(raw);
  return Number.isFinite(n) ? Math.max(min, n) : fallback;
}

const PORT = process.env.PORT || 8050;
const HOST = process.env.HOST || '127.0.0.1';
const BASE_URL = process.env.BASE_URL || '';
const API_KEY = process.env.API_KEY || '';
const DATA_FILE = process.env.DATA_FILE || path.resolve(process.cwd(), 'data', 'pemanggilan.json');

// Sheet pull configuration. SHEET_SOURCE=none disables background pull.
const SHEET_SOURCE = String(process.env.SHEET_SOURCE || 'none').trim().toLowerCase();
const SHEET_PULL_INTERVAL_MS = envNumber('SHEET_PULL_INTERVAL_MS', 15000, 1000);
const VISIBLE_DELAY_MS = envNumber('VISIBLE_DELAY_MS', 10000, 0);
const SHEET_KEY_COLUMN = process.env.SHEET_KEY_COLUMN || 'NOMOR UJI';
const SHEET_PULL_URL = process.env.SHEET_PULL_URL || '';
const SHEET_PULL_TOKEN = process.env.SHEET_PULL_TOKEN || '';
const SHEET_ID = process.env.SHEET_ID || '';
const SHEET_NAME = process.env.SHEET_NAME || 'IDENTIFIKASI';
const GOOGLE_APPLICATION_CREDENTIALS = process.env.GOOGLE_APPLICATION_CREDENTIALS || '';
const GOOGLE_TOKEN_URL = process.env.GOOGLE_TOKEN_URL || 'https://oauth2.googleapis.com/token';
const GOOGLE_SHEETS_API_BASE = (process.env.GOOGLE_SHEETS_API_BASE || 'https://sheets.googleapis.com/v4').replace(/\/+$/, '');

// Evaluation form write-back target: the Apps Script Web App (see apps-script/poll.gs).
// When unset, evaluations are still stored in DATA_FILE and marked unsynced.
const SHEET_WEBAPP_URL = process.env.SHEET_WEBAPP_URL || '';
const SHEET_WEBAPP_KEY = process.env.SHEET_WEBAPP_KEY || API_KEY;
const SHEET_WEBAPP_TIMEOUT_MS = Number(process.env.SHEET_WEBAPP_TIMEOUT_MS || 15000);

// Sheet columns the evaluator may fill. Must match EDITABLE_COLUMNS in poll.gs.
const EVALUATION_FIELDS = [
  'PRA UJI', 'PIT LIFT',
  'EFISIENSI', 'PENYIMPANGAN S1', 'PENYIMPANGAN S2', 'PENYIMPANGAN S3',
  'EFISISENSI REM PARKIR', 'SIDE SLIP',
  'S1 KANAN', 'S1 KIRI', 'S2 KANAN', 'S2 KIRI', 'S3 KANAN', 'S3 KIRI',
  'HANDBRAKE KA', 'HANDBRAKE KI',
  'LAMPU KANAN', 'LAMPU KIRI', 'KEGELAPAN KACA',
  'OPASITAS', 'CO', 'HC (ppm)', 'BAHAN BAKAR',
  'SPEED', 'SOUND LEVEL',
  'CATATAN TEKNIS', 'CATATAN LAIN', 'PENYERAHAN',
  'TANDA 1', 'TANDA 2', 'HASIL UJI',
];

function emptyData() {
  return {
    headers: [],
    rows: {},
    order: [],
    lastSync: null,
    commands: [],
    devices: {},
    paused: false,
    sync: { configured: false, source: null, lastAttemptAt: null, lastSuccessAt: null, lastError: null },
  };
}

function normalizeData(d) {
  if (!d || typeof d !== 'object') return emptyData();
  if (!Array.isArray(d.headers)) d.headers = [];
  if (!d.rows || typeof d.rows !== 'object') d.rows = {};
  if (!Array.isArray(d.order)) d.order = Object.keys(d.rows);
  if (!Array.isArray(d.commands)) d.commands = [];
  if (!d.devices || typeof d.devices !== 'object') d.devices = {};
  if (typeof d.paused !== 'boolean') d.paused = false;
  if (!('lastSync' in d)) d.lastSync = null;
  if (!d.sync || typeof d.sync !== 'object') d.sync = {};
  if (typeof d.sync.configured !== 'boolean') d.sync.configured = SHEET_SOURCE !== 'none';
  if (!('source' in d.sync)) d.sync.source = SHEET_SOURCE !== 'none' ? SHEET_SOURCE : null;
  if (!('lastAttemptAt' in d.sync)) d.sync.lastAttemptAt = null;
  if (!('lastSuccessAt' in d.sync)) d.sync.lastSuccessAt = d.lastSync || null;
  if (!('lastError' in d.sync)) d.sync.lastError = null;
  return d;
}

fs.mkdirSync(path.dirname(DATA_FILE), { recursive: true });
if (!fs.existsSync(DATA_FILE)) fs.writeFileSync(DATA_FILE, JSON.stringify(emptyData(), null, 2));

function loadData() {
  try {
    return normalizeData(JSON.parse(fs.readFileSync(DATA_FILE, 'utf8')));
  } catch {
    return normalizeData(emptyData());
  }
}
function saveData(d) { fs.writeFileSync(DATA_FILE, JSON.stringify(d, null, 2)); }

// A common play request only stays valid for this long. After that it is
// considered stale and dropped, so devices that never confirm (old APKs,
// network loss) cannot replay it forever and the web button stops showing
// "Menunggu...".
const PLAY_REQUEST_TTL_MS = Number(process.env.PLAY_REQUEST_TTL_MS || 120000);

function clearPlayRequest(v, now = new Date().toISOString()) {
  v.playRequestedAt = null;
  v.playRequestId = null;
  v.playTargetDevice = null;
  v.updatedAt = now;
}

function expireStalePlayRequests(d) {
  const now = Date.now();
  let changed = false;
  for (const id of Object.keys(d.rows || {})) {
    const v = d.rows[id];
    if (!v || !v.playRequestedAt) continue;
    // Already confirmed played: settle the request.
    if (v.playedAt) {
      clearPlayRequest(v, new Date(now).toISOString());
      changed = true;
      continue;
    }
    const t = Date.parse(v.playRequestedAt);
    if (!Number.isFinite(t) || now - t > PLAY_REQUEST_TTL_MS) {
      clearPlayRequest(v, new Date(now).toISOString());
      changed = true;
    }
  }
  return changed;
}

function auth(req, res, next) {
  if (!API_KEY) return next();
  const key = req.header('X-API-Key') || req.query.apiKey;
  if (key !== API_KEY) return res.status(401).json({ error: 'unauthorized' });
  next();
}

const app = express();
app.use(cors());
app.use(express.json({ limit: '10mb' }));

const WEB_DIR = path.resolve(ROOT, 'web');
app.use(express.static(WEB_DIR, {
  setHeaders: (res, filePath) => {
    if (filePath.endsWith('.html')) res.setHeader('Cache-Control', 'no-store');
  },
}));
app.get('/', (req, res) => {
  const idx = path.join(WEB_DIR, 'index.html');
  res.setHeader('Cache-Control', 'no-store');
  if (fs.existsSync(idx)) return res.sendFile(idx);
  res.json({ ok: true, service: 'pemanggilan', endpoints: ['/health','/api/meta','/api/vehicles'] });
});
app.get(['/display', '/display.html', '/pemanggilan/display', '/pemanggilan/display.html'], (req, res) => {
  const file = path.join(WEB_DIR, 'display.html');
  res.setHeader('Cache-Control', 'no-store');
  if (fs.existsSync(file)) return res.sendFile(file);
  res.status(404).json({ error: 'display not found' });
});
app.get('/health', (req, res) => res.json({ ok: true, service: 'pemanggilan' }));
// also under /pemanggilan? handled by path prefix? cloudflared strips? Actually service receives full path /pemanggilan/...
// We'll support both by mounting routers? Simpler: make all routes work with optional prefix.

function normalizePrefix(req, res, next) { next(); }

// Helper to get data
app.get(['/pemanggilan/health', '/health'], (req, res) => res.json({ ok: true, service: 'pemanggilan' }));

// Sheet result helpers / delayed visibility
function sheetResultOf(raw) {
  return String((raw && raw['HASIL UJI']) ?? '').trim().toUpperCase();
}

function isVisibleVehicle(v, nowMs = Date.now()) {
  if (!v || v.status === 'done') return false;
  if (!v.visibleAfter) return true;
  const t = Date.parse(v.visibleAfter);
  return !Number.isFinite(t) || t <= nowMs;
}

function visibleItems(d, nowMs = Date.now()) {
  const ids = (d.order || []).slice().reverse();
  return ids.map(id => d.rows[id]).filter(Boolean).filter(v => isVisibleVehicle(v, nowMs));
}

function resolveRowId(raw, keyColumn) {
  let id = null;
  if (keyColumn && raw[keyColumn] != null && String(raw[keyColumn]).trim() !== '') id = String(raw[keyColumn]).trim();
  if (!id) {
    for (const c of ['NOMOR UJI', 'ID', 'id', 'Id']) {
      if (raw[c] != null && String(raw[c]).trim() !== '') { id = String(raw[c]).trim(); break; }
    }
  }
  if (!id) {
    const plate = raw['NOMOR KENDARAAN'] || raw['plate'] || raw['Plate'] || '';
    if (String(plate).trim() !== '') id = String(plate).trim();
    else id = 'row-' + Math.random().toString(36).slice(2, 10);
  }
  if (!id || id === '|') id = 'row-' + Math.random().toString(36).slice(2, 10);
  return id;
}

function applyIngest(d, body, { source = 'api', holdMs = VISIBLE_DELAY_MS } = {}) {
  const headers = Array.isArray(body.headers) ? body.headers : [];
  const rows = Array.isArray(body.rows) ? body.rows : [];
  const keyColumn = body.keyColumn || SHEET_KEY_COLUMN;
  if (headers.length) d.headers = headers;

  let created = 0, updated = 0, held = 0;
  const nowMs = Date.now();
  const now = new Date(nowMs).toISOString();
  const incomingIds = new Set();

  for (const raw of rows) {
    if (!raw || typeof raw !== 'object') continue;
    const id = resolveRowId(raw, keyColumn);
    incomingIds.add(id);
    const existing = d.rows[id];
    const prevResult = existing ? sheetResultOf(existing.raw) : null;
    const nextResult = sheetResultOf(raw);
    const resultChanged = !existing || prevResult !== nextResult;

    const record = {
      id,
      raw,
      status: existing ? existing.status : 'pending',
      calledCount: existing ? (existing.calledCount || 0) : 0,
      lastCalledAt: existing ? existing.lastCalledAt : null,
      doneAt: existing ? existing.doneAt : null,
      playRequestedAt: existing ? existing.playRequestedAt : null,
      playedAt: existing ? existing.playedAt : null,
      playTargetDevice: existing ? existing.playTargetDevice : null,
      playRequestId: existing ? existing.playRequestId : null,
      playResult: existing ? existing.playResult : null,
      playError: existing ? existing.playError : null,
      // Locally stored evaluation survives the periodic poll; the synced copy
      // lives in the sheet and reappears in raw after the next poll.
      evaluation: existing ? existing.evaluation : null,
      createdAt: existing ? existing.createdAt : now,
      updatedAt: now,
    };
    if (existing && existing.visibleAfter) record.visibleAfter = existing.visibleAfter;
    if (existing && existing.resultChangedAt) record.resultChangedAt = existing.resultChangedAt;

    if (resultChanged) {
      record.resultChangedAt = now;
      if (holdMs > 0) {
        record.visibleAfter = new Date(nowMs + holdMs).toISOString();
        held++;
      } else {
        delete record.visibleAfter;
      }
    }

    if (existing) updated++; else created++;
    d.rows[id] = record;
    if (!d.order.includes(id)) d.order.push(id);
  }

  // Remove rows no longer present in the sheet
  for (const id of Object.keys(d.rows)) {
    if (!incomingIds.has(id)) {
      delete d.rows[id];
      const idx = d.order.indexOf(id);
      if (idx !== -1) d.order.splice(idx, 1);
    }
  }

  d.lastSync = now;
  return { received: rows.length, created, updated, held, total: d.order.length, source };
}

// Meta
function metaHandler(req, res) {
  const d = loadData();
  const sync = d.sync || {};
  res.json({
    headers: d.headers,
    count: visibleItems(d).length,
    lastSync: d.lastSync,
    paused: !!d.paused,
    sync: {
      configured: SHEET_SOURCE !== 'none',
      source: SHEET_SOURCE !== 'none' ? SHEET_SOURCE : null,
      lastAttemptAt: sync.lastAttemptAt || null,
      lastSuccessAt: sync.lastSuccessAt || d.lastSync || null,
      lastError: sync.lastError || null,
      intervalMs: SHEET_PULL_INTERVAL_MS,
    },
  });
}
app.get(['/pemanggilan/api/meta', '/api/meta'], auth, metaHandler);

// Ingest
function ingestHandler(req, res) {
  const d = loadData();
  const stats = applyIngest(d, req.body || {}, { source: 'api', holdMs: VISIBLE_DELAY_MS });
  saveData(d);
  res.json({
    ok: true,
    received: stats.received,
    created: stats.created,
    updated: stats.updated,
    held: stats.held,
    total: stats.total,
  });
}
app.post(['/pemanggilan/api/ingest', '/api/ingest'], auth, ingestHandler);

// List vehicles
function listHandler(req, res) {
  const d = loadData();
  if (expireStalePlayRequests(d)) saveData(d);
  const status = req.query.status;
  let items = visibleItems(d);
  if (status) items = items.filter(v => v.status === status);
  res.json({ headers: d.headers, lastSync: d.lastSync, items });
}
app.get(['/pemanggilan/api/vehicles', '/api/vehicles'], auth, listHandler);

function getOneHandler(req, res) {
  const d = loadData();
  const v = d.rows[req.params.id];
  if (!v) return res.status(404).json({ error: 'not found' });
  res.json(v);
}
app.get(['/pemanggilan/api/vehicles/:id', '/api/vehicles/:id'], auth, getOneHandler);

function callHandler(req, res) {
  const d = loadData();
  const v = d.rows[req.params.id];
  if (!v) return res.status(404).json({ error: 'not found' });
  v.status = v.status === 'done' ? 'done' : 'called';
  v.calledCount = (v.calledCount || 0) + 1;
  v.lastCalledAt = new Date().toISOString();
  // The vehicle was announced: any pending web play request is satisfied.
  if (v.playRequestedAt) clearPlayRequest(v, v.lastCalledAt);
  v.updatedAt = v.lastCalledAt;
  saveData(d);
  res.json({ ok: true, vehicle: v });
}
app.post(['/pemanggilan/api/vehicles/:id/call', '/api/vehicles/:id/call'], auth, callHandler);

function doneHandler(req, res) {
  const d = loadData();
  const v = d.rows[req.params.id];
  if (!v) return res.status(404).json({ error: 'not found' });
  v.status = 'done';
  v.doneAt = new Date().toISOString();
  v.updatedAt = new Date().toISOString();
  saveData(d);
  res.json({ ok: true, vehicle: v });
}
app.post(['/pemanggilan/api/vehicles/:id/done', '/api/vehicles/:id/done'], auth, doneHandler);

// ===== Evaluation form =====

async function postToSheet(body) {
  if (!SHEET_WEBAPP_URL) return { synced: false, error: 'SHEET_WEBAPP_URL belum diatur di .env' };
  try {
    const res = await fetch(SHEET_WEBAPP_URL, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(SHEET_WEBAPP_TIMEOUT_MS),
    });
    const text = await res.text();
    let json;
    try { json = JSON.parse(text); }
    catch { return { synced: false, error: `respons bukan JSON (HTTP ${res.status})` }; }
    if (!res.ok || !json.ok) return { synced: false, error: json.error || `HTTP ${res.status}` };
    return { synced: true, result: json };
  } catch (err) {
    const msg = err && err.name === 'TimeoutError' ? 'timeout ke Apps Script' : String((err && err.message) || err);
    return { synced: false, error: msg };
  }
}

async function evaluationHandler(req, res) {
  const d = loadData();
  const v = d.rows[req.params.id];
  if (!v) return res.status(404).json({ error: 'not found' });
  const body = req.body || {};
  const input = body.values && typeof body.values === 'object' ? body.values : null;
  if (!input) return res.status(400).json({ error: 'values required' });

  const values = {};
  for (const field of EVALUATION_FIELDS) {
    if (!Object.prototype.hasOwnProperty.call(input, field)) continue;
    const val = input[field];
    values[field] = val == null ? '' : String(val).trim();
  }
  if (!Object.keys(values).length) return res.status(400).json({ error: 'no editable fields' });

  const key = String((v.raw && (v.raw['NOMOR UJI'] || v.raw['NOMOR KENDARAAN'])) || v.id).trim();
  const submittedAt = new Date().toISOString();
  const { synced, error, result } = await postToSheet({
    action: 'saveEvaluation',
    apiKey: SHEET_WEBAPP_KEY,
    key,
    values: { ...values, WAKTU: '@now' },
  });

  v.evaluation = {
    values,
    submittedAt,
    syncedAt: synced ? new Date().toISOString() : null,
    syncError: synced ? null : (error || 'gagal sinkron'),
    sheetRow: result && result.row ? result.row : null,
  };
  // Reflect immediately; the next poll overwrites raw with the sheet's truth.
  if (synced) Object.assign(v.raw, values);
  v.updatedAt = submittedAt;
  saveData(d);
  res.json({
    ok: true,
    synced,
    syncError: v.evaluation.syncError,
    warning: synced ? null : 'Tersimpan di server, belum tersinkron ke sheet',
    vehicle: v,
  });
}
app.post(['/pemanggilan/api/vehicles/:id/evaluation', '/api/vehicles/:id/evaluation'], auth, evaluationHandler);

app.get(['/pemanggilan/api/sheet/ping', '/api/sheet/ping'], auth, async (req, res) => {
  const r = await postToSheet({ action: 'ping', apiKey: SHEET_WEBAPP_KEY });
  res.json(r.synced
    ? { ok: true, configured: true, sheet: r.result.sheet, rows: r.result.rows }
    : { ok: false, configured: !!SHEET_WEBAPP_URL, error: r.error });
});

// reset status (optional) back to pending
function resetHandler(req, res) {
  const d = loadData();
  const v = d.rows[req.params.id];
  if (!v) return res.status(404).json({ error: 'not found' });
  v.status = 'pending';
  v.updatedAt = new Date().toISOString();
  saveData(d);
  res.json({ ok: true, vehicle: v });
}
app.post(['/pemanggilan/api/vehicles/:id/reset', '/api/vehicles/:id/reset'], auth, resetHandler);

// Request playback of a vehicle (from web app)
// Idempotent: if a play is already pending for this vehicle+device, return existing
function playReqHandler(req, res) {
  const d = loadData();
  expireStalePlayRequests(d);
  const v = d.rows[req.params.id];
  if (!v) return res.status(404).json({ error: 'not found' });
  const targetDevice = (req.body && req.body.targetDevice) || null;

  // Check if there's already a pending play for this vehicle+device
  const alreadyPending = v.playRequestedAt && !v.playedAt &&
    (v.playTargetDevice === null || v.playTargetDevice === targetDevice);

  if (alreadyPending) {
    // Return existing pending request - don't create duplicate
    saveData(d);
    return res.json({ ok: true, vehicle: v, duplicate: true });
  }

  // Generate a unique play request ID for idempotency tracking. A new request
  // also resets the previous played state so the UI shows it as pending again.
  const playRequestId = 'play-' + Math.random().toString(36).slice(2, 12);
  const now = new Date().toISOString();
  v.playRequestedAt = now;
  v.playTargetDevice = targetDevice;
  v.playRequestId = playRequestId;
  v.playedAt = null;
  v.playResult = null;
  v.playError = null;
  v.updatedAt = now;
  saveData(d);
  res.json({ ok: true, vehicle: v, playRequestId });
}
app.post(['/pemanggilan/api/vehicles/:id/play', '/api/vehicles/:id/play'], auth, playReqHandler);

function playedHandler(req, res) {
  const d = loadData();
  const v = d.rows[req.params.id];
  if (!v) return res.status(404).json({ error: 'not found' });
  const body = req.body || {};
  v.playedAt = new Date().toISOString();
  v.playResult = body.success === false ? 'failed' : 'success';
  v.playError = body.error || null;
  // Terminal: drop the request so it is never replayed and the web button
  // stops showing "Menunggu...".
  clearPlayRequest(v, v.playedAt);
  saveData(d);
  res.json({ ok: true, vehicle: v });
}
app.post(['/pemanggilan/api/vehicles/:id/played', '/api/vehicles/:id/played'], auth, playedHandler);

// Commands (for web-triggered test plays)
app.post(['/pemanggilan/api/commands', '/api/commands'], auth, (req, res) => {
  const d = loadData();
  const body = req.body || {};
  const cmd = {
    id: 'cmd-' + Math.random().toString(36).slice(2, 10),
    type: body.type || 'test',
    plate: body.plate || '',
    gagal: !!body.gagal,
    targetDevice: body.targetDevice || null,
    createdAt: new Date().toISOString(),
    doneAt: null,
    result: null,
    error: null,
  };
  d.commands.push(cmd);
  saveData(d);
  res.json({ ok: true, command: cmd });
});

app.get(['/pemanggilan/api/commands', '/api/commands'], auth, (req, res) => {
  const d = loadData();
  let cmds = d.commands || [];
  if (req.query.pending === '1' || req.query.pending === 'true') {
    cmds = cmds.filter(c => !c.doneAt);
  }
  res.json({ commands: cmds });
});

app.post(['/pemanggilan/api/commands/:id/done', '/api/commands/:id/done'], auth, (req, res) => {
  const d = loadData();
  const c = (d.commands || []).find(x => x.id === req.params.id);
  if (!c) return res.status(404).json({ error: 'not found' });
  const body = req.body || {};
  c.doneAt = new Date().toISOString();
  c.result = body.success === false ? 'failed' : 'success';
  c.error = body.error || null;
  saveData(d);
  res.json({ ok: true, command: c });
});

// Device registry
app.post(['/pemanggilan/api/devices/register', '/api/devices/register'], auth, (req, res) => {
  const d = loadData();
  const body = req.body || {};
  const id = body.id || ('dev-' + Math.random().toString(36).slice(2, 10));
  d.devices[id] = {
    id,
    name: body.name || id,
    lastSeen: new Date().toISOString(),
    createdAt: (d.devices[id] && d.devices[id].createdAt) || new Date().toISOString(),
  };
  saveData(d);
  res.json({ ok: true, device: d.devices[id] });
});

app.get(['/pemanggilan/api/devices', '/api/devices'], auth, (req, res) => {
  const d = loadData();
  const now = Date.now();
  const list = Object.values(d.devices || {}).map(dev => ({
    ...dev,
    online: (now - new Date(dev.lastSeen).getTime()) < 90000,
  }));
  res.json({ devices: list });
});

// Pause/resume queue
app.post(['/pemanggilan/api/pause', '/api/pause'], auth, (req, res) => {
  const d = loadData();
  const body = req.body || {};
  if (typeof body.paused === 'boolean') d.paused = body.paused;
  else d.paused = !d.paused;
  saveData(d);
  res.json({ ok: true, paused: d.paused });
});
app.get(['/pemanggilan/api/pause', '/api/pause'], auth, (req, res) => {
  const d = loadData();
  res.json({ paused: !!d.paused });
});

// Clear queue (pending plays/commands)
app.post(['/pemanggilan/api/queue/clear', '/api/queue/clear'], auth, (req, res) => {
  const d = loadData();
  // remove pending commands
  d.commands = (d.commands || []).filter(c => c.doneAt);
  // reset pending play requests
  for (const id of Object.keys(d.rows || {})) {
    const v = d.rows[id];
    if (v.playRequestedAt && !v.playedAt) {
      v.playRequestedAt = null;
      v.playTargetDevice = null;
      v.playRequestId = null;
      v.playResult = null;
      v.playError = null;
      v.updatedAt = new Date().toISOString();
    }
  }
  saveData(d);
  res.json({ ok: true });
});

// Clear all (for testing)
app.post(['/pemanggilan/api/clear', '/api/clear'], auth, (req, res) => {
  saveData(emptyData());
  res.json({ ok: true });
});

// Background Sheet pull (Apps Script Web App for interim, Google Sheets API for SA mode)
if (SHEET_SOURCE !== 'none') {
  startSheetPuller({
    source: SHEET_SOURCE,
    intervalMs: SHEET_PULL_INTERVAL_MS,
    url: SHEET_PULL_URL,
    token: SHEET_PULL_TOKEN,
    keyColumn: SHEET_KEY_COLUMN,
    credentialsPath: GOOGLE_APPLICATION_CREDENTIALS,
    sheetId: SHEET_ID,
    sheetName: SHEET_NAME,
    tokenUrl: GOOGLE_TOKEN_URL,
    apiBase: GOOGLE_SHEETS_API_BASE,
  }, async (payload) => {
    const d = loadData();
    const stats = applyIngest(d, payload, { source: SHEET_SOURCE, holdMs: VISIBLE_DELAY_MS });
    const now = new Date().toISOString();
    d.sync = {
      ...(d.sync || {}),
      configured: true,
      source: SHEET_SOURCE,
      lastAttemptAt: now,
      lastSuccessAt: now,
      lastError: null,
    };
    saveData(d);
    console.log(`[sheet-pull] ok source=${SHEET_SOURCE} received=${stats.received} created=${stats.created} updated=${stats.updated} held=${stats.held} total=${stats.total}`);
  }, (err) => {
    const message = String((err && err.message) || err);
    try {
      const d = loadData();
      const now = new Date().toISOString();
      d.sync = {
        ...(d.sync || {}),
        configured: true,
        source: SHEET_SOURCE,
        lastAttemptAt: now,
        lastError: message,
        lastSuccessAt: (d.sync && d.sync.lastSuccessAt) || d.lastSync || null,
      };
      saveData(d);
    } catch (e) {
      console.error('[sheet-pull] failed to persist error:', e.message);
    }
    console.error('[sheet-pull] error:', message);
  });
} else {
  console.log('[sheet-pull] disabled (SHEET_SOURCE=none)');
}

function wantsAutoOpenDisplay() {
  const raw = process.env.AUTO_OPEN_DISPLAY;
  if (raw !== undefined && raw !== '') {
    return !['0', 'false', 'no', 'off'].includes(String(raw).trim().toLowerCase());
  }
  return process.platform === 'win32';
}

function findChromeExecutable() {
  const override = process.env.CHROME_PATH;
  if (override && fs.existsSync(override)) return override;
  if (process.platform === 'win32') {
    const roots = [process.env.PROGRAMFILES, process.env['PROGRAMFILES(X86)'], process.env.LOCALAPPDATA].filter(Boolean);
    for (const root of roots) {
      const candidate = path.join(root, 'Google', 'Chrome', 'Application', 'chrome.exe');
      if (fs.existsSync(candidate)) return candidate;
    }
  } else if (process.platform === 'darwin') {
    const candidate = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
    if (fs.existsSync(candidate)) return candidate;
  } else {
    for (const candidate of ['/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser']) {
      if (fs.existsSync(candidate)) return candidate;
    }
  }
  return null;
}

function openDisplayBrowser() {
  if (!wantsAutoOpenDisplay()) return;
  const openHost = (HOST === '0.0.0.0' || HOST === '::') ? 'localhost' : HOST;
  const url = process.env.DISPLAY_URL || `http://${openHost}:${PORT}/display.html`;
  const exe = findChromeExecutable();
  if (!exe) {
    console.warn(`[display] Chrome tidak ditemukan; buka manual: ${url}`);
    return;
  }
  const args = process.env.DISPLAY_CHROME_ARGS
    ? process.env.DISPLAY_CHROME_ARGS.split(/\s+/).filter(Boolean)
    : ['--incognito', '--autoplay-policy=no-user-gesture-required'];
  if (!args.some(a => a.startsWith('--app='))) args.push(`--app=${url}`);
  try {
    const child = spawn(exe, args, { detached: true, stdio: 'ignore' });
    child.on('error', err => console.warn('[display] gagal membuka Chrome:', err.message));
    child.unref();
    console.log(`[display] membuka Chrome: ${exe} ${args.join(' ')}`);
  } catch (err) {
    console.warn('[display] gagal membuka Chrome:', err.message);
  }
}

app.listen(PORT, HOST, () => {
  console.log(`pemanggilan backend listening on ${HOST}:${PORT}`);
  openDisplayBrowser();
});
