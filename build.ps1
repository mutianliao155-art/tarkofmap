# build.ps1 —— 一条命令编出带版本号的 TarkovLocalMap.exe
#
# 为什么要有这个脚本：版本号现在有三个落点，手工敲容易只改一处：
#   1) version.go 的 appVersion / buildStamp（页面右上角、app.log、进程工具栏 tip）
#   2) versioninfo.json（exe 属性 → 详细信息里的版本、描述、版权）
#   3) rsrc_windows_amd64.syso（把图标 + 上面的 versioninfo 合进一个资源段）
# 而且 Go 链接器只认一个带 .rsrc 段的 syso，图标和版本不能各生成一个，
# 否则报 “too many .rsrc sections”。
#
# 用法：
#   .\build.ps1                 # 用 version.go 里写的版本号编
#   .\build.ps1 -Version 1.0.1  # 临时指定版本（不改 version.go，只这一轮生效）
#   .\build.ps1 -Bump patch     # 升版本号并写回 version.go + versioninfo.json（minor/major 同理）
#   .\build.ps1 -SkipDeploy     # 只编不部署（产物在 .build\TarkovLocalMap.check.exe）

param(
    [string]$Version = '',
    [ValidateSet('', 'patch', 'minor', 'major')]
    [string]$Bump = '',
    [switch]$SkipDeploy,
    [switch]$SkipTests
)

$ErrorActionPreference = 'Stop'
$W = $PSScriptRoot
Set-Location $W

$go    = Join-Path $W '.build\go\bin\go.exe'
$gvi   = Join-Path $W '.build\gopath\bin\goversioninfo.exe'
$ico   = Join-Path $W 'TarkovLocalMap.ico'
$viJson = Join-Path $W 'versioninfo.json'
$viGo   = Join-Path $W 'version.go'
$out    = Join-Path $W '.build\TarkovLocalMap.check.exe'

foreach ($p in @($go, $gvi, $ico, $viJson, $viGo)) {
    if (-not (Test-Path $p)) { throw "缺文件：$p（.build 里的工具链要先用 README 里的办法装回来）" }
}

# --- 1. 定版本号 ---------------------------------------------------------
$src = Get-Content $viGo -Raw -Encoding UTF8
if ($Version -eq '') {
    $m = [regex]::Match($src, 'appVersion\s*=\s*"([^"]+)"')
    if (-not $m.Success) { throw "version.go 里找不到 appVersion" }
    $Version = $m.Groups[1].Value
}

if ($Bump -ne '') {
    $parts = $Version.Split('.')
    while ($parts.Count -lt 3) { $parts += '0' }
    $maj = [int]$parts[0]; $min = [int]$parts[1]; $pat = [int]$parts[2]
    switch ($Bump) {
        'major' { $maj++; $min = 0; $pat = 0 }
        'minor' { $min++; $pat = 0 }
        'patch' { $pat++ }
    }
    $Version = "$maj.$min.$pat"
}

if ($Version -notmatch '^\d+\.\d+\.\d+$') { throw "版本号要形如 1.0.0，收到：$Version" }

# 写回 version.go（把 Bump 的结果固化下来）
if ($Bump -ne '' -or $src -notmatch "appVersion\s*=\s*`"$([regex]::Escape($Version))`"") {
    $src2 = [regex]::Replace($src, 'appVersion\s*=\s*"[^"]+"', "appVersion = `"$Version`"")
    [System.IO.File]::WriteAllText($viGo, $src2, (New-Object System.Text.UTF8Encoding($false)))
    Write-Host "version.go -> $Version"
}

# 写回 versioninfo.json（FixedFileInfo 和 StringFileInfo 里共有 4 个版本字段）
$vj = Get-Content $viJson -Raw -Encoding UTF8
$pp = $Version.Split('.')
$vj = [regex]::Replace($vj, '("FileVersion":\s*\{\s*"Major":\s*)\d+', "`${1}$($pp[0])")
$vj = [regex]::Replace($vj, '("Minor":\s*)\d+', "`${1}$($pp[1])")
$vj = [regex]::Replace($vj, '("Patch":\s*)\d+', "`${1}$($pp[2])")
$vj = [regex]::Replace($vj, '"(FileVersion|ProductVersion)":\s*"\d+\.\d+\.\d+"', "`"`${1}`": `"$Version`"")
[System.IO.File]::WriteAllText($viJson, $vj, (New-Object System.Text.UTF8Encoding($false)))

# --- 2. 生成资源 syso（图标 + 版本信息，必须一个文件）--------------------
Write-Host "生成 rsrc_windows_amd64.syso（图标 + 版本 $Version）"
& $gvi -icon $ico -o (Join-Path $W 'rsrc_windows_amd64.syso') $viJson
if ($LASTEXITCODE -ne 0) { throw "goversioninfo 失败（exit $LASTEXITCODE）" }

# --- 3. 编译 -------------------------------------------------------------
$env:GOROOT      = Join-Path $W '.build\go'
$env:GOCACHE     = Join-Path $W '.build\gocache'
$env:GOPATH      = Join-Path $W '.build\gopath'
$env:TMP         = Join-Path $W '.build\tmp'
$env:TEMP        = Join-Path $W '.build\tmp'
$env:GOPROXY     = 'off'          # 依赖已经在 .build\gopath 里，别再联网
$env:GOTOOLCHAIN = 'local'        # 别让 go 顺手去下别的工具链

if (-not (Test-Path $env:TMP)) { New-Item -ItemType Directory -Force -Path $env:TMP | Out-Null }

if (-not $SkipTests) {
    Write-Host 'go vet'
    & $go vet .
    if ($LASTEXITCODE -ne 0) { throw "go vet 失败" }
    Write-Host 'go test'
    & $go test ./...
    if ($LASTEXITCODE -ne 0) { throw "go test 失败" }
}

$stamp = (Get-Date).ToString('yyyy-MM-ddTHH:mm')
$ldflags = "-H windowsgui -s -w -X main.appVersion=$Version -X main.buildStamp=$stamp"
# -H windowsgui 不能省：省了编成控制台子系统（Subsystem=3），双击会挂一个黑框。
# -s -w 去符号表，exe 小 6MB 左右。
Write-Host "go build v$Version ($stamp)"
& $go build -trimpath -ldflags $ldflags -o $out .
if ($LASTEXITCODE -ne 0) { throw "go build 失败（exit $LASTEXITCODE）" }

# --- 4. 自检：版本资源 + 子系统 ------------------------------------------
$vi = (Get-Item $out).VersionInfo
$b  = [System.IO.File]::ReadAllBytes($out)
$pe = [BitConverter]::ToInt32($b, 0x3C)
$sub = [BitConverter]::ToInt16($b, $pe + 0x5C)
Write-Host ''
Write-Host "  文件        $(Split-Path $out -Leaf)  $('{0:N0}' -f (Get-Item $out).Length) 字节"
Write-Host "  FileVersion $($vi.FileVersion)"
Write-Host "  ProductName $($vi.ProductName)"
Write-Host "  Subsystem   $sub$(if ($sub -eq 2) { ' (GUI ✓)' } else { ' (CONSOLE ✗ 会挂黑框)' })"
if ($sub -ne 2) { throw 'Subsystem 不是 2，-H windowsgui 没生效' }
if ($vi.FileVersion -ne $Version) { throw "exe 里的版本号是 $($vi.FileVersion)，不是 $Version" }

# --- 5. 部署 -------------------------------------------------------------
if (-not $SkipDeploy) {
    Get-Process TarkovLocalMap -ErrorAction SilentlyContinue | Stop-Process -Force
    Start-Sleep -Milliseconds 900
    $tgt = Join-Path $W 'TarkovLocalMap.exe'
    if (Test-Path $tgt) {
        $bak = Join-Path (Join-Path $W 'backup') ("TarkovLocalMap.exe." + (Get-Date -Format 'yyyyMMdd-HHmmss'))
        New-Item -ItemType Directory -Force -Path (Split-Path $bak) | Out-Null
        Copy-Item $tgt $bak -Force
        Write-Host "  已备份 $(Split-Path $bak -Leaf)"
        # 只留最近 3 个历史 exe（AGENTS.md 约定；此前漏实现，backup/ 曾堆到 2.3 GB）
        $hist = @(Get-ChildItem -LiteralPath (Split-Path $bak) -Filter 'TarkovLocalMap.exe.*' -File |
                  Sort-Object Name)
        if ($hist.Count -gt 3) {
            $drop = @($hist)[0..($hist.Count - 4)]
            $drop | Remove-Item -Force
            Write-Host "  已清理旧备份 $($drop.Count) 个，保留最近 3 个"
        }
    }
    Copy-Item $out $tgt -Force
    Start-Process -FilePath $tgt -WorkingDirectory $W
    Start-Sleep -Seconds 3
    $p = Get-Process TarkovLocalMap -ErrorAction SilentlyContinue
    if ($p) { Write-Host "  已启动 pid $($p[0].Id) 窗口 [$($p[0].MainWindowTitle)]" }
    else { Write-Host '  警告：进程没起来，看 app.log' }
}

Write-Host ''
Write-Host "完成：v$Version"
