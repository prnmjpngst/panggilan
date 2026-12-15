$ErrorActionPreference = 'Stop'

$Root = Split-Path -Parent $PSScriptRoot
$Backend = Join-Path $Root 'backend'

if (-not (Get-Command node -ErrorAction SilentlyContinue)) {
  throw 'Node.js belum terpasang. Install Node.js 20+ dari https://nodejs.org lalu jalankan script ini lagi.'
}
if (-not (Get-Command npm -ErrorAction SilentlyContinue)) {
  throw 'npm belum terpasang. Install Node.js 20+ dari https://nodejs.org lalu jalankan script ini lagi.'
}

Write-Host "[setup] Node.js $(node -v), npm $(npm -v)"
Push-Location $Backend
try {
  Write-Host '[setup] Menginstal dependensi backend...'
  if (Test-Path 'package-lock.json') {
    npm ci --omit=dev --no-audit --no-fund
    if ($LASTEXITCODE -ne 0) { npm install --omit=dev --no-audit --no-fund }
  } else {
    npm install --omit=dev --no-audit --no-fund
  }
  if ($LASTEXITCODE -ne 0) { throw 'npm install gagal.' }

  $envFile = Join-Path $Backend '.env'
  if (-not (Test-Path $envFile)) {
    Copy-Item (Join-Path $Backend '.env.example') $envFile
    $content = Get-Content $envFile -Raw
    $content = $content -replace '(?m)^API_KEY=change-me-in-production\s*$', 'API_KEY=panggilan-dev-key-2026-change-me'
    Set-Content -Path $envFile -Value $content -NoNewline
    Write-Host '[setup] .env dibuat dari .env.example. Edit SHEET_SOURCE/SHEET_PULL_URL atau kredensial Google sesuai kebutuhan.'
  } else {
    Write-Host '[setup] .env sudah ada; tidak ditimpa.'
  }

  New-Item -ItemType Directory -Force -Path (Join-Path $Backend 'data') | Out-Null
  if (-not (Test-Path (Join-Path $Backend 'data/pemanggilan.json'))) {
    Write-Warning 'data/pemanggilan.json belum ada. Copy snapshot data ke backend/data/pemanggilan.json atau aktifkan SHEET_SOURCE di .env.'
  }

  Write-Host '[setup] Instalasi selesai.'
  Write-Host '[setup] Jalankan: cd backend; npm start'
  Write-Host '[setup] Operator: http://127.0.0.1:8050/  |  Display: http://127.0.0.1:8050/display.html'
} finally {
  Pop-Location
}
