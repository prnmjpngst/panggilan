$ErrorActionPreference = 'Stop'

$Root = Split-Path -Parent $PSScriptRoot
$Backend = Join-Path $Root 'backend'
$Prebuilt = Join-Path $Backend 'prebuilt\windows-amd64\panggilan-backend.exe'
$TargetExe = Join-Path $Backend 'panggilan-backend.exe'

Push-Location $Backend
try {
  if (Test-Path $Prebuilt) {
    Write-Host "[setup] Memakai binary Go prebuilt: $Prebuilt"
    Copy-Item $Prebuilt $TargetExe -Force
  } else {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
      throw 'Go belum terpasang dan binary prebuilt tidak ditemukan. Install Go 1.22+ dari https://go.dev/dl.'
    }
    Write-Host "[setup] Go $(go version)"
    Write-Host '[setup] Membangun backend Go dari source...'
    go build -o panggilan-backend.exe .
    if ($LASTEXITCODE -ne 0) { throw 'go build gagal.' }
  }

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
