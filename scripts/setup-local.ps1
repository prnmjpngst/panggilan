$ErrorActionPreference = 'Stop'

$Root = Split-Path -Parent $PSScriptRoot
$Backend = Join-Path $Root 'backend'

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
  throw 'Go belum terpasang. Install Go 1.22+ dari https://go.dev/dl lalu jalankan script ini lagi.'
}

Write-Host "[setup] Go $(go version)"
Push-Location $Backend
try {
  Write-Host '[setup] Membangun backend Go...'
  go build -o panggilan-backend.exe .
  if ($LASTEXITCODE -ne 0) { throw 'go build gagal.' }

  $envFile = Join-Path $Backend '.env'
  if (-not (Test-Path $envFile)) {
    Copy-Item (Join-Path $Backend '.env.example') $envFile
    $content = Get-Content $envFile -Raw
    $content = $content -replace '(?m)^API_KEY=change-me-in-production\s*$', 'API_KEY=panggilan-dev-key-2026-change-me'
    Set-Content -Path $envFile -Value $content -NoNewline
    Write-Host '[setup] .env dibuat dari .env.example (default: SHEET_SOURCE=google_sheets). Isi GOOGLE_APPLICATION_CREDENTIALS dan SHEET_ID.'
  } else {
    Write-Host '[setup] .env sudah ada; tidak ditimpa.'
  }

  New-Item -ItemType Directory -Force -Path (Join-Path $Backend 'data') | Out-Null
  if (-not (Test-Path (Join-Path $Backend 'data/pemanggilan.db')) -and -not (Test-Path (Join-Path $Backend 'data/pemanggilan.json'))) {
    Write-Warning 'data/pemanggilan.db dan snapshot JSON belum ada. Data bisa diisi lewat pull Sheet atau copy snapshot ke backend/data/pemanggilan.json.'
  }

  Write-Host '[setup] Instalasi selesai.'
  Write-Host '[setup] Jalankan: cd backend; .\panggilan-backend.exe'
  Write-Host '[setup] Operator: http://127.0.0.1:8050/  |  Display: http://127.0.0.1:8050/display.html'
} finally {
  Pop-Location
}
