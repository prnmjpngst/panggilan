import fs from 'node:fs';
import crypto from 'node:crypto';

const READONLY_SCOPE = 'https://www.googleapis.com/auth/spreadsheets.readonly';
const DEFAULT_TIMEOUT_MS = 15000;

export function normalizePullPayload(body) {
  if (!body || typeof body !== 'object') throw new Error('respons bukan objek');
  if (body.ok === false) throw new Error(body.error || 'sumber sheet mengembalikan error');
  if (!Array.isArray(body.headers)) throw new Error('headers tidak valid');
  if (!Array.isArray(body.rows)) throw new Error('rows tidak valid');

  const headers = body.headers.map(h => String(h ?? '').trim());
  if (!headers.length) throw new Error('headers kosong');

  const rows = body.rows
    .filter(r => r && typeof r === 'object' && !Array.isArray(r))
    .filter(r => Object.values(r).some(v => v !== '' && v !== null && v !== undefined));

  return {
    headers,
    rows,
    keyColumn: body.keyColumn ? String(body.keyColumn) : undefined,
  };
}

async function fetchJson(url, options, timeoutMs, label) {
  const res = await fetch(url, { ...options, signal: AbortSignal.timeout(timeoutMs) });
  const text = await res.text();
  let json;
  try {
    json = JSON.parse(text);
  } catch {
    throw new Error(`${label}: respons bukan JSON (HTTP ${res.status})`);
  }
  if (!res.ok) {
    const detail = json && json.error && json.error.message ? ` - ${json.error.message}` : '';
    throw new Error(`${label}: HTTP ${res.status}${detail}`);
  }
  return json;
}

export async function fetchAppsScriptRows({ url, token, timeoutMs = DEFAULT_TIMEOUT_MS }) {
  if (!url) throw new Error('SHEET_PULL_URL belum diatur');
  let target;
  try {
    target = new URL(url);
  } catch {
    throw new Error('SHEET_PULL_URL tidak valid');
  }
  if (token) target.searchParams.set('token', token);
  const json = await fetchJson(target, {
    headers: { Accept: 'application/json', 'User-Agent': 'Panggilan-Backend' },
  }, timeoutMs, 'apps_script');
  return normalizePullPayload(json);
}

export function parseServiceAccount(credentialsPath) {
  let raw;
  try {
    raw = fs.readFileSync(credentialsPath, 'utf8');
  } catch (err) {
    throw new Error(`gagal membaca kredensial Google: ${err.message}`);
  }
  let creds;
  try {
    creds = JSON.parse(raw);
  } catch {
    throw new Error('kredensial Google bukan JSON valid');
  }
  if (!creds.client_email || !creds.private_key) {
    throw new Error('kredensial Google tidak memiliki client_email/private_key');
  }
  return creds;
}

function b64url(value) {
  return Buffer.from(value).toString('base64url');
}

export function makeAssertion(creds, tokenUrl, nowSec = Math.floor(Date.now() / 1000)) {
  const header = b64url(JSON.stringify({ alg: 'RS256', typ: 'JWT' }));
  const claim = b64url(JSON.stringify({
    iss: creds.client_email,
    scope: READONLY_SCOPE,
    aud: tokenUrl,
    iat: nowSec,
    exp: nowSec + 3600,
  }));
  const signer = crypto.createSign('RSA-SHA256');
  signer.update(`${header}.${claim}`);
  signer.end();
  const signature = signer.sign(creds.private_key).toString('base64url');
  return `${header}.${claim}.${signature}`;
}

const tokenCache = new Map();

async function getAccessToken({ credentialsPath, tokenUrl, timeoutMs = DEFAULT_TIMEOUT_MS }) {
  const creds = parseServiceAccount(credentialsPath);
  const cacheKey = `${credentialsPath}|${tokenUrl}|${creds.client_email}`;
  const cached = tokenCache.get(cacheKey);
  if (cached && cached.expiresAt > Date.now() + 60000) return cached.token;

  const assertion = makeAssertion(creds, tokenUrl);
  const body = new URLSearchParams({
    grant_type: 'urn:ietf:params:oauth:grant-type:jwt-bearer',
    assertion,
  });
  const json = await fetchJson(tokenUrl, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body,
  }, timeoutMs, 'google_oauth');
  if (!json.access_token) throw new Error('google_oauth: access_token tidak ada');

  const expiresIn = Math.max(60, Number(json.expires_in) || 3600);
  tokenCache.set(cacheKey, { token: json.access_token, expiresAt: Date.now() + expiresIn * 1000 });
  return json.access_token;
}

export async function fetchGoogleSheetsRows({
  credentialsPath,
  sheetId,
  sheetName,
  keyColumn,
  tokenUrl,
  apiBase,
  timeoutMs = DEFAULT_TIMEOUT_MS,
}) {
  if (!credentialsPath) throw new Error('GOOGLE_APPLICATION_CREDENTIALS belum diatur');
  if (!sheetId) throw new Error('SHEET_ID belum diatur');
  if (!sheetName) throw new Error('SHEET_NAME belum diatur');
  if (!tokenUrl) throw new Error('GOOGLE_TOKEN_URL belum diatur');
  if (!apiBase) throw new Error('GOOGLE_SHEETS_API_BASE belum diatur');

  const token = await getAccessToken({ credentialsPath, tokenUrl, timeoutMs });
  const range = `'${String(sheetName).replace(/'/g, "''")}'`;
  const url = `${apiBase}/spreadsheets/${encodeURIComponent(sheetId)}/values/${encodeURIComponent(range)}`
    + '?valueRenderOption=FORMATTED_VALUE&dateTimeRenderOption=FORMATTED_STRING';
  const json = await fetchJson(url, {
    headers: { Authorization: `Bearer ${token}`, Accept: 'application/json' },
  }, timeoutMs, 'google_sheets');

  const values = Array.isArray(json.values) ? json.values : [];
  if (!values.length) throw new Error('google_sheets: sheet kosong / tidak ada data');

  const headers = values[0].map(v => String(v ?? '').trim());
  const rows = [];
  for (const row of values.slice(1)) {
    if (!Array.isArray(row)) continue;
    const obj = {};
    headers.forEach((h, i) => { obj[h] = row[i] ?? ''; });
    if (Object.values(obj).some(v => v !== '' && v !== null && v !== undefined)) rows.push(obj);
  }

  return normalizePullPayload({
    ok: true,
    headers,
    rows,
    keyColumn: keyColumn || 'NOMOR UJI',
  });
}

export function startSheetPuller(options, onPayload, onError) {
  const source = String(options.source || 'none').trim().toLowerCase();
  if (source === 'none') return { stop() {} };
  if (source !== 'apps_script' && source !== 'google_sheets') {
    throw new Error(`SHEET_SOURCE tidak dikenal: ${source}`);
  }

  const intervalMs = Math.max(1000, Number(options.intervalMs) || 15000);
  let stopped = false;
  let running = false;
  let timer = null;

  const fetchRows = () => {
    if (source === 'google_sheets') return fetchGoogleSheetsRows(options);
    return fetchAppsScriptRows(options);
  };

  const schedule = () => {
    if (stopped) return;
    timer = setTimeout(tick, intervalMs);
  };

  async function tick() {
    if (stopped || running) return;
    running = true;
    try {
      const payload = await fetchRows();
      await onPayload(payload);
    } catch (err) {
      try {
        await onError(err);
      } catch (inner) {
        console.error('[sheet-pull] onError failed:', inner.message);
      }
    } finally {
      running = false;
      schedule();
    }
  }

  tick();
  return {
    stop() {
      stopped = true;
      if (timer) clearTimeout(timer);
    },
  };
}
