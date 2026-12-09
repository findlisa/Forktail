$ErrorActionPreference = "Stop"

$RootDir = Split-Path -Parent $PSScriptRoot
Push-Location $RootDir

try {
    # Ensure Go is in PATH if installed at D:\dev\go\bin
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        if (Test-Path "D:\dev\go\bin\go.exe") {
            $env:PATH = "D:\dev\go\bin;" + $env:PATH
        }
    }

    Write-Host "==> [1/3] Building offline React frontend into internal/ui/dist ..." -ForegroundColor Cyan
    if (-not (Test-Path (Join-Path $RootDir "web\node_modules"))) {
        pnpm --dir web install --frozen-lockfile
        if ($LASTEXITCODE -ne 0) {
            pnpm --dir web install
            if ($LASTEXITCODE -ne 0) { throw "pnpm install failed" }
        }
    }

    pnpm --dir web build
    if ($LASTEXITCODE -ne 0) { throw "Frontend build failed" }

    # Keep .gitkeep present so git working tree remains clean
    $gitkeep = Join-Path $RootDir "internal\ui\dist\.gitkeep"
    if (-not (Test-Path $gitkeep)) {
        New-Item -ItemType File -Path $gitkeep -Force | Out-Null
    }

    Write-Host "==> [2/3] Compiling pure-Go Windows executable (CGO_ENABLED=0) ..." -ForegroundColor Cyan
    New-Item -ItemType Directory -Path (Join-Path $RootDir "dist") -Force | Out-Null

    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"

    $outPath = Join-Path $RootDir "dist\cove.exe"
    go build -trimpath -ldflags="-s -w" -o $outPath ./cmd/cove
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }

    Write-Host "==> [3/3] Build complete!" -ForegroundColor Green
    $item = Get-Item $outPath
    $sizeMB = [math]::Round($item.Length / 1MB, 2)
    Write-Host ("    Output : {0}" -f $item.FullName)
    Write-Host ("    Size   : {0} MB ({1} bytes)" -f $sizeMB, $item.Length)
} finally {
    Pop-Location
}
