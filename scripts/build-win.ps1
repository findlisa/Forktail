param(
    [string]$Version = "0.9.0"
)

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

    $ReleaseDir = Join-Path $RootDir ("dist\v{0}" -f $Version)

    Write-Host ("==> [1/2] Building offline React frontend into internal/ui/dist (v{0}) ..." -f $Version) -ForegroundColor Cyan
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

    New-Item -ItemType Directory -Path $ReleaseDir -Force | Out-Null

    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"

    $appPath = Join-Path $ReleaseDir "Forktail.exe"

    # Clean up stale .old binaries if no longer locked, and rename currently running target .exe so go build never fails with file-in-use
    Get-ChildItem -Path $ReleaseDir -Filter "*.old" -ErrorAction SilentlyContinue | Remove-Item -Force -ErrorAction SilentlyContinue
    if (Test-Path $appPath) {
        try {
            Remove-Item -LiteralPath $appPath -Force -ErrorAction Stop
        } catch {
            $oldBackup = "$appPath." + [guid]::NewGuid().ToString("N").Substring(0,6) + ".old"
            Move-Item -LiteralPath $appPath -Destination $oldBackup -Force
        }
    }

    Write-Host "==> [2/2] Building Forktail.exe (Standalone Portable Desktop Window mode) ..." -ForegroundColor Cyan
    go build -trimpath -tags marc_app -ldflags="-s -w -H=windowsgui -X main.Version=$Version" -o $appPath ./cmd/forktail
    if ($LASTEXITCODE -ne 0) { throw "go build Forktail.exe failed" }

    # Write concise portable README inside dist/v<Version>/
    $readmePath = Join-Path $ReleaseDir "README.txt"
    $readmeContent = @"
Forktail v$Version Windows 绿色便携桌面版
============================================================

双击 Forktail.exe 即可启动独立桌面应用窗口（免安装、零注册表、零外网依赖）：

- 无命令行黑框，使用 Windows WebView2 Runtime 启动自绘标题栏窗口；缺少 Runtime 时会回退到默认浏览器。
- 窗口独立 Profile 存放在 <数据目录>\app-profile，不污染个人浏览器与系统 AppData。
- 右下角系统托盘常驻 Forktail 图标，右键可快速打开工作台、打开数据目录或安全退出。
- 首次启动弹窗默认将数据目录设为 D:\Forktail（可在首次引导或「设置 -> 通知与系统」中随时修改）。
"@
    Set-Content -Path $readmePath -Value $readmeContent -Encoding UTF8

    Write-Host "==> Build complete! Release folder: $ReleaseDir" -ForegroundColor Green
    $item = Get-Item $appPath
    $sizeMB = [math]::Round($item.Length / 1MB, 2)
    Write-Host ("    {0,-16} : {1} MB ({2} bytes)" -f $item.Name, $sizeMB, $item.Length)
} finally {
    Pop-Location
}
