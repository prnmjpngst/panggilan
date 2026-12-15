import express from 'express';
import cors from 'cors';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..');

const PORT = process.env.PORT || 8050;
const BASE_URL = process.env.BASE_URL || '';
const API_KEY = process.env.API_KEY || '';
const DATA_FILE = process.env.DATA_FILE || path.resolve(process.cwd(), 'data', 'pemanggilan.json');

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

fs.mkdirSync(path.dirname(DATA_FILE), { recursive: true });
if (!fs.existsSync(DATA_FILE)) {
  fs.writeFileSync(DATA_FILE, JSON.stringify({ headers: [], rows: {}, order: [], lastSync: null, commands: [], devices: {}, paused: false }, null, 2));
}

function loadData() {
  try {
    const d = JSON.parse(fs.readFileSync(DATA_FILE, 'utf8'));
    if (!Array.isArray(d.commands)) d.commands = [];
    if (!d.devices || typeof d.devices !== 'object') d.devices = {};
    if (typeof d.paused !== 'boolean') d.paused = false;
    return d;
  } catch { return { headers: [], rows: {}, order: [], lastSync: null, commands: [], devices: {}, paused: false }; }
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
app.get('/health', (req, res) => res.json({ ok: true, service: 'pemanggilan' }));
// also under /pemanggilan? handled by path prefix? cloudflared strips? Actually service receives full path /pemanggilan/...
// We'll support both by mounting routers? Simpler: make all routes work with optional prefix.

function normalizePrefix(req, res, next) { next(); }

// Helper to get data
app.get(['/pemanggilan/health', '/health'], (req, res) => res.json({ ok: true, service: 'pemanggilan' }));

// Meta
function metaHandler(req, res) {
  const d = loadData();
  res.json({ headers: d.headers, count: d.order.length, lastSync: d.lastSync, paused: !!d.paused });
}
app.get(['/pemanggilan/api/meta', '/api/meta'], auth, metaHandler);

// Ingest
function ingestHandler(req, res) {
  const body = req.body || {};
  const headers = Array.isArray(body.headers) ? body.headers : [];
  const rows = Array.isArray(body.rows) ? body.rows : [];
  const keyColumn = body.keyColumn || null;
  const d = loadData();
  if (headers.length) d.headers = headers;
  let created = 0, updated = 0;
  const now = new Date().toISOString();
  const incomingIds = new Set();
  for (const raw of rows) {
    if (!raw || typeof raw !== 'object') continue;
    let id = null;
    if (keyColumn && raw[keyColumn] != null && String(raw[keyColumn]).trim() !== '') id = String(raw[keyColumn]).trim();
    if (!id) {
      // try common id columns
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
    incomingIds.add(id);
    const existing = d.rows[id];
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
  saveData(d);
  res.json({ ok: true, received: rows.length, created, updated, total: d.order.length });
}
app.post(['/pemanggilan/api/ingest', '/api/ingest'], auth, ingestHandler);

// List vehicles
function listHandler(req, res) {
  const d = loadData();
  if (expireStalePlayRequests(d)) saveData(d);
  const status = req.query.status;
  const ids = (d.order || []).slice().reverse();
  let items = ids.map(id => d.rows[id]).filter(Boolean);
  if (status) items = items.filter(v => v.status === status);
  // attach normalized convenience fields? keep raw; client maps. But provide id.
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
  saveData({ headers: [], rows: {}, order: [], lastSync: null, commands: [], devices: {}, paused: false });
  res.json({ ok: true });
});

app.listen(PORT, '127.0.0.1', () => console.log(`pemanggilan backend listening on 127.0.0.1:${PORT}`));