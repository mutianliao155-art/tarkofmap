# build.ps1 —— 一条命令编出带版本号的 TarkovLocalMap.exe
#
# 为什么要有这个脚本：版本号现在有三个落点，手工敲容易只改一处：
#   1) version.go 的 appVersion / buildStamp（页面右上角、app.log、进程工具栏 tip）
#   2) versioninfo.json（exe 属性 → 详细信息里的版本、描述、版权）
#   3) rsrc_windows_amd64.syso（把图标 + 上面的 versioninfo 合进一个资源段）
# 而且 Go 链接器只认一个带 .rsrc 段的 syso，图标和版本不能各生成一个，
# 否则报 “too many .rsrc sections”。
#
# 事务边界（v1.2.88 起，P0-9）：
#   * `go vet` / `go test` 挪到**改版本三件套之前** —— 测试不过绝不污染版本号与 syso；
#   * 改版本文件 → 生成 syso → `go build` → PE 自检，任何一步抛错都在 catch 里把
#     version.go / versioninfo.json 还原成原字节、rsrc_windows_amd64.syso 还原成原字节，再 rethrow；
#   * 只传 -Version 不传 -Bump 时不永久改写：编译自检完就把三件套还原回去。
#
# 用法：
#   .\build.ps1                 # 用 version.go 里写的版本号编
#   .\build.ps1 -Version 1.0.1  # 临时指定版本（不改 version.go，只这一轮生效）
#   .\build.ps1 -Bump patch     # 升版本号并写回 version.go + versioninfo.json（minor/major 同理）
#   .\build.ps1 -SkipDeploy     # 只编不部署（产物在 .build\TarkovLocalMap.check.exe）
#   .\build.ps1 -SkipTests      # 跳过 go vet / go test（只给明确的调试场景用，正式出包别带）

param(
    [string]$Version = '',
    [ValidateSet('', 'patch', 'minor', 'major')]
    [string]$Bump = '',
    [switch]$SkipDeploy,
    [switch]$SkipTests,
    [string]$ToolchainRoot = 'D:\AI\04-开发环境',
    [string]$DeployDir = 'D:\AI\11-独立AI应用\塔科夫地图'
)

$ErrorActionPreference = 'Stop'
$W = $PSScriptRoot
Set-Location $W
if (-not $SkipDeploy -and (-not $DeployDir -or -not (Test-Path -LiteralPath $DeployDir -PathType Container))) {
    throw "部署目录不存在，已取消部署：$DeployDir"
}

# 共享工具链与离线模块缓存，仓库内 .build 只存构建产物、编译缓存和临时文件。
$goRoot = Join-Path $ToolchainRoot 'Go'
$goPath = Join-Path $ToolchainRoot 'GoCache\path'
$go     = Join-Path $goRoot 'bin\go.exe'
$gvi    = Join-Path $goPath 'bin\goversioninfo.exe'
$ico   = Join-Path $W 'TarkovLocalMap.ico'
$viJson = Join-Path $W 'versioninfo.json'
$viGo   = Join-Path $W 'version.go'
$syso   = Join-Path $W 'rsrc_windows_amd64.syso'
$out    = Join-Path $W '.build\TarkovLocalMap.check.exe'

foreach ($need in @($go, $gvi, $ico, $viJson, $viGo)) {
    if (-not (Test-Path -LiteralPath $need -PathType Leaf)) { throw "缺文件：$need，请检查源码或 -ToolchainRoot" }
}

# --- 0. 先把原始状态收进内存（回滚用，必须早于任何写盘）------------------
$origGo   = [System.IO.File]::ReadAllBytes($viGo)
$origJson = [System.IO.File]::ReadAllBytes($viJson)
$origSyso = $null
if (Test-Path $syso) { $origSyso = [System.IO.File]::ReadAllBytes($syso) }
$origGoText = [System.Text.Encoding]::UTF8.GetString($origGo)
$origJsonText = [System.Text.Encoding]::UTF8.GetString($origJson)

# 字节级还原：不做「重新序列化」，原文件什么形状就回什么形状。
function Restore-VersionFiles {
    [System.IO.File]::WriteAllBytes($viGo, $origGo)
    [System.IO.File]::WriteAllBytes($viJson, $origJson)
    if ($null -ne $origSyso) {
        [System.IO.File]::WriteAllBytes($syso, $origSyso)
    } else {
        # 头一次在本机跑、本来就没有 syso：按还原后的 json 重新生成一份
        & $gvi -icon $ico -o $syso $viJson | Out-Null
    }
}

# --- 1. 定版本号 ---------------------------------------------------------
$src = $origGoText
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
$pp = $Version.Split('.')

# --- 2. 编译环境 ---------------------------------------------------------
$env:GOROOT      = $goRoot
$env:GOCACHE     = Join-Path $W '.build\gocache'
$env:GOPATH      = $goPath
$env:GOMODCACHE  = Join-Path $goPath 'pkg\mod'
$env:GOENV       = 'off'
$env:GOWORK      = 'off'
$env:GONOPROXY   = 'none'
$env:TMP         = Join-Path $W '.build\tmp'
$env:TEMP        = Join-Path $W '.build\tmp'
$env:GOPROXY     = 'off'          # 只使用本地模块缓存
$env:GOTOOLCHAIN = 'local'        # 别让 go 顺手去下别的工具链

if (-not (Test-Path $env:TMP)) { New-Item -ItemType Directory -Force -Path $env:TMP | Out-Null }

# --- 3. 测试闸门（在改任何版本文件之前跑）--------------------------------
# 顺序是有意的：vet/test 失败时磁盘上还是上一版的 version.go / versioninfo.json /
# rsrc_windows_amd64.syso，不会出现「版本号已经跳了、exe 还是旧的」这种半截状态。
if (-not $SkipTests) {
    if (Test-Path 'tools\contract_check.py') { python tools/contract_check.py; if ($LASTEXITCODE -ne 0) { throw "contract_check 失败" } }
    Write-Host 'go vet'
    & $go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet 失败（exit $LASTEXITCODE）" }
    Write-Host 'go test'
    & $go test ./...
    if ($LASTEXITCODE -ne 0) { throw "go test 失败（exit $LASTEXITCODE）" }
}

# --- 4. 事务：写版本三件套 → 生成 syso → 编译 → PE 自检 -------------------
$stamp = (Get-Date).ToString('yyyy-MM-ddTHH:mm')
$ldflags = "-H windowsgui -s -w -X main.appVersion=$Version -X main.buildStamp=$stamp"
# -H windowsgui 不能省：省了编成控制台子系统（Subsystem=3），双击会挂一个黑框。
# -s -w 去符号表，exe 小 6MB 左右。
$touchedVersionFiles = ($Bump -ne '')

try {
    # 4.1 version.go：把 Bump 的结果固化下来
    if ($Bump -ne '' -or $src -notmatch "appVersion\s*=\s*`"$([regex]::Escape($Version))`"") {
        $src2 = [regex]::Replace($src, 'appVersion\s*=\s*"[^"]+"', "appVersion = `"$Version`"")
        if ($src2 -ne $src) {
            [System.IO.File]::WriteAllText($viGo, $src2, (New-Object System.Text.UTF8Encoding($false)))
            $touchedVersionFiles = $true
            Write-Host "version.go -> $Version"
        }
    }

    # 4.2 versioninfo.json：FixedFileInfo 里 FileVersion / ProductVersion 各三个数字，
    #     StringFileInfo 里 FileVersion / ProductVersion 两个字符串，共 8 个字段。
    #     major 以前只改了 FileVersion.Major，ProductVersion.Major 一直停在老值。
    $vj = $origJsonText
    $vj = [regex]::Replace($vj, '("FileVersion":\s*\{\s*"Major":\s*)\d+', "`${1}$($pp[0])")
    $vj = [regex]::Replace($vj, '("ProductVersion":\s*\{\s*"Major":\s*)\d+', "`${1}$($pp[0])")
    $vj = [regex]::Replace($vj, '("Minor":\s*)\d+', "`${1}$($pp[1])")
    $vj = [regex]::Replace($vj, '("Patch":\s*)\d+', "`${1}$($pp[2])")
    $vj = [regex]::Replace($vj, '"(FileVersion|ProductVersion)":\s*"\d+\.\d+\.\d+"', "`"`${1}`": `"$Version`"")
    if ($vj -ne $origJsonText) {
        [System.IO.File]::WriteAllText($viJson, $vj, (New-Object System.Text.UTF8Encoding($false)))
        $touchedVersionFiles = $true
    }

    # 4.3 生成资源 syso（图标 + 版本信息，必须一个文件）
    Write-Host "生成 rsrc_windows_amd64.syso（图标 + 版本 $Version）"
    & $gvi -icon $ico -o $syso $viJson
    if ($LASTEXITCODE -ne 0) { throw "goversioninfo 失败（exit $LASTEXITCODE）" }

    # 4.4 编译
    Write-Host "go build v$Version ($stamp)"
    & $go build -trimpath -ldflags $ldflags -o $out .
    if ($LASTEXITCODE -ne 0) { throw "go build 失败（exit $LASTEXITCODE）" }

    # 4.5 自检：版本资源 + 子系统
    $vi = (Get-Item $out).VersionInfo
    $b  = [System.IO.File]::ReadAllBytes($out)
    $pe = [BitConverter]::ToInt32($b, 0x3C)
    $sub = [BitConverter]::ToInt16($b, $pe + 0x5C)
    Write-Host ''
    Write-Host "  文件        $(Split-Path $out -Leaf)  $('{0:N0}' -f (Get-Item $out).Length) 字节"
    Write-Host "  FileVersion $($vi.FileVersion)"
    Write-Host "  ProductVersion $($vi.ProductVersion)"
    Write-Host "  ProductName $($vi.ProductName)"
    Write-Host "  Subsystem   $sub$(if ($sub -eq 2) { ' (GUI ✓)' } else { ' (CONSOLE ✗ 会挂黑框)' })"
    if ($sub -ne 2) { throw 'Subsystem 不是 2，-H windowsgui 没生效' }
    if ($vi.FileVersion -ne $Version) { throw "exe 里的版本号是 $($vi.FileVersion)，不是 $Version" }
} catch {
    Write-Host "！编译事务失败，回滚版本三件套：$($_.Exception.Message)"
    try {
        Restore-VersionFiles
        Write-Host '  已还原 version.go / versioninfo.json / rsrc_windows_amd64.syso'
    } catch {
        Write-Host "  回滚也失败了（版本文件现在可能与源码不一致，手工核对）：$($_.Exception.Message)"
    }
    throw
}

# --- 5. 只传 -Version 不传 -Bump：这一轮不永久改写版本文件 ----------------
# 与参数注释「临时指定版本（不改 version.go，只这一轮生效）」对齐：
# 上面写盘只是为了让 syso 和 ldflags 都对准同一个版本号，编完就还回去。
if ($Bump -eq '' -and $touchedVersionFiles) {
    Restore-VersionFiles
    Write-Host "  （未传 -Bump，按临时版本处理）已还原 version.go / versioninfo.json / rsrc_windows_amd64.syso"
}

# --- 6. 部署 -------------------------------------------------------------
if (-not $SkipDeploy) {
    $deployRoot = (Resolve-Path -LiteralPath $DeployDir).Path
    $tgt = Join-Path $deployRoot 'TarkovLocalMap.exe'
    $bakDir = Join-Path $deployRoot 'backup'
    Write-Host "  部署目录    $deployRoot"

    # 停旧进程：先按进程对象停掉，再等它真的退出。
    # 以前是固定 Start-Sleep 900ms —— 慢机上句柄还没放完就开始拷，会拷出半个 exe。
    $old = @(Get-Process TarkovLocalMap -ErrorAction SilentlyContinue)
    if ($old.Count -gt 0) {
        $old | Stop-Process -Force
        try { $old | Wait-Process -Timeout 8 -ErrorAction SilentlyContinue } catch { }
        $alive = @(Get-Process TarkovLocalMap -ErrorAction SilentlyContinue)
        if ($alive.Count -gt 0) { throw "旧进程 8 秒内没退出（pid $($alive[0].Id)），不覆盖正在运行的文件" }
        # 旧进程的 WebView2 子进程（msedgewebview2.exe）在父进程退出后还要收尾、放开
        # webview2-data。立刻起新进程时实测会卡在 WebView2 初始化：HTTP 服务正常、
        # app.log 没有 "native window hwnd=" 行，窗口一直隐藏 → 用户看到「地图打不开了」。
        Start-Sleep -Milliseconds 1500
    }

    $bak = ''
    if (Test-Path $tgt) {
        New-Item -ItemType Directory -Force -Path $bakDir | Out-Null
        $bak = Join-Path $bakDir ("TarkovLocalMap.exe." + (Get-Date -Format 'yyyyMMdd-HHmmss'))
        Copy-Item $tgt $bak -Force
        Write-Host "  已备份 $(Split-Path $bak -Leaf)"
        # 只留最近 3 份（AGENTS.md 约定；此前漏实现，backup/ 曾堆到 2.3 GB）。
        # 只轮转「TarkovLocalMap.exe.<8位日期>-<6位时间>」这一种名字，别把手工放进来的
        # 其它历史 exe 一起删。坑：-Filter 走的是 Win32 通配，只认 * 和 ?，
        # `-Filter 'TarkovLocalMap.exe.[0-9]*'` 实测匹配 **0 个**（字符类被当字面量），
        # 所以 -Filter 只做粗筛，精确匹配交给正则。
        # 排序按 LastWriteTime 倒序而不是文件名：文件名只到秒，跨天补出包时字典序会留错。
        $hist = @(Get-ChildItem -LiteralPath $bakDir -Filter 'TarkovLocalMap.exe.*' -File |
                  Where-Object { $_.Name -match '^TarkovLocalMap\.exe\.\d{8}-\d{6}$' } |
                  Sort-Object LastWriteTime -Descending)
        if ($hist.Count -gt 3) {
            $drop = @($hist | Select-Object -Skip 3)
            $drop | Remove-Item -Force
            Write-Host "  已清理旧备份 $($drop.Count) 个，保留最近 3 个"
        }
    }

    # 覆盖 exe 是整段部署里唯一会破坏「现在能跑的那份」的动作 → 单独事务
    try {
        Copy-Item $out $tgt -Force
    } catch {
        if ($bak -ne '' -and (Test-Path $bak)) {
            try {
                Copy-Item $bak $tgt -Force
                Write-Host "  已从备份还原 $(Split-Path $bak -Leaf)"
            } catch {
                Write-Host "  还原也失败，手工把 $bak 拷回 $tgt：$($_.Exception.Message)"
            }
        }
        throw "部署失败已回滚：$($_.Exception.Message)"
    }

    # --- 7. 健康检查：进程活着 + /app-version 回的就是这个版本 -------------
    # 以前 Start-Process 之后只 Start-Sleep 3 秒看一眼进程在不在，进程在就报「完成」。
    # 端口被占、bind 失败、起的是上一版 exe，全都照样 exit 0。
    $urlFile = Join-Path $deployRoot 'url.txt'
    $startAt = Get-Date
    $proc = Start-Process -FilePath $tgt -WorkingDirectory $deployRoot -PassThru
    $okUrl = ''
    $okBody = ''
    $lastErr = '还没拿到任何应答'
    $deadline = $startAt.AddSeconds(10)

    while ((Get-Date) -lt $deadline) {
        Start-Sleep -Milliseconds 500
        $p = Get-Process -Id $proc.Id -ErrorAction SilentlyContinue
        if (-not $p) { throw "启动失败：TarkovLocalMap 起来就退了（pid $($proc.Id)），看 app.log" }

        # 候选地址：url.txt 是这一轮新写的就用它（端口可能被占、回退到随机端口），
        # 没有新 url.txt 就退回固定端口 8787 再试一次。
        $cands = @()
        if (Test-Path $urlFile) {
            $fresh = ((Get-Item $urlFile).LastWriteTime -ge $startAt.AddSeconds(-1))
            if ($fresh) {
                $u = (Get-Content $urlFile -Raw -Encoding UTF8).Trim()
                if ($u -ne '') { $cands += $u }
            }
        }
        $cands += 'http://127.0.0.1:8787/'

        foreach ($base in ($cands | Select-Object -Unique)) {
            $ep = $base.TrimEnd('/') + '/app-version'
            try {
                $r = Invoke-WebRequest -Uri $ep -UseBasicParsing -TimeoutSec 2
                $body = [string]$r.Content
                if ($body -match [regex]::Escape($Version)) { $okUrl = $ep; $okBody = $body; break }
                $lastErr = "$ep 回的版本不对：$body"
            } catch {
                $lastErr = "$ep 不通：$($_.Exception.Message)"
            }
        }
        if ($okUrl -ne '') { break }
    }

    if ($okUrl -eq '') { throw "健康检查超时：10 秒内没等到 v$Version 就绪（最后一次：$lastErr）" }

    # --- 8. 原生窗口就绪门禁（2026-12-22 实测踩坑）---------------------------
    # 服务就绪 ≠ 窗口出来：WebView2 初始化卡住时 /app-version 照样 200，但 app.log
    # 不会写 "native window hwnd="，窗口隐藏。以本 pid 的这行日志为准，等不到就重启。
    $logPath = Join-Path $deployRoot 'app.log'
    function Wait-NativeWindowLine([int]$procId, [string]$path, [int]$seconds) {
        $until = (Get-Date).AddSeconds($seconds)
        while ((Get-Date) -lt $until) {
            if (Test-Path -LiteralPath $path) {
                $hit = Select-String -LiteralPath $path -Pattern ('\[' + $procId + '\] native window hwnd=') -Quiet -ErrorAction SilentlyContinue
                if ($hit) { return $true }
            }
            Start-Sleep -Milliseconds 500
        }
        return $false
    }
    $winReady = Wait-NativeWindowLine -procId $proc.Id -path $logPath -seconds 15
    for ($try = 1; -not $winReady -and $try -le 2; $try++) {
        Write-Host "  窗口没出来（app.log 无本 pid 的 native window 行）→ 结束 pid $($proc.Id) 后重试 $try/2"
        try { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue } catch { }
        Start-Sleep -Milliseconds 2000
        $proc = Start-Process -FilePath $tgt -WorkingDirectory $deployRoot -PassThru
        $winReady = Wait-NativeWindowLine -procId $proc.Id -path $logPath -seconds 15
    }
    if (-not $winReady) {
        Write-Host "  警告：服务正常但 15 秒内没等到原生窗口（app.log 无 native window 行），可手工重启程序"
    } else {
        Write-Host "  原生窗口就绪（app.log 已写 native window hwnd）"
    }

    $p = Get-Process -Id $proc.Id -ErrorAction SilentlyContinue
    Write-Host "  已启动 pid $($proc.Id) 窗口 [$($p.MainWindowTitle)]"
    Write-Host "  健康检查 GET $okUrl"
    Write-Host "    → $okBody"
}

Write-Host ''
Write-Host "完成：v$Version"
