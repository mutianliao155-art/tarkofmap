$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
Add-Type -AssemblyName System.Runtime.WindowsRuntime | Out-Null
$null = [Windows.Media.Ocr.OcrEngine, Windows.Foundation, ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapDecoder, Windows.Foundation, ContentType=WindowsRuntime]
$null = [Windows.Globalization.Language, Windows.Foundation, ContentType=WindowsRuntime]
$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -like 'IAsyncOperation*' })[0]
function Await($op, $t) {
  $task = $asTask.MakeGenericMethod($t).Invoke($null, @($op))
  $task.Wait(-1) | Out-Null
  if ($task.Exception) { $e = $task.Exception; while ($e.InnerException) { $e = $e.InnerException }; throw $e }
  $task.Result
}
$Path = $env:OCR_IMAGE
if (-not $Path -or -not (Test-Path -LiteralPath $Path)) { throw 'image not found' }
$Scale = 1.0
if ($env:OCR_SCALE) { $Scale = [double]$env:OCR_SCALE }
if ($Scale -gt 1.0) {
  # 放大后再识别：带鱼屏 3440x1440 的截图直接读会把「化学品 - 3」的数字吃掉，
  # 只剩「化 学 品」，于是匹配到「化学品 - 1」。放大两倍数字就认出来了。
  Add-Type -AssemblyName System.Drawing
  $srcImg = [System.Drawing.Image]::FromFile($Path)
  $tw = [int]($srcImg.Width * $Scale); $th = [int]($srcImg.Height * $Scale)
  $bigBmp = New-Object System.Drawing.Bitmap $tw, $th
  $gfx = [System.Drawing.Graphics]::FromImage($bigBmp)
  $gfx.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
  $gfx.DrawImage($srcImg, 0, 0, $tw, $th)
  $gfx.Dispose()
  $srcImg.Dispose()
  $ms = New-Object System.IO.MemoryStream
  $bigBmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
  $bigBmp.Dispose()
  $ms.Position = 0
} else {
  $bytes = [System.IO.File]::ReadAllBytes($Path)
  $ms = New-Object System.IO.MemoryStream
  $ms.Write($bytes, 0, $bytes.Length)
  $ms.Position = 0
}
$ras = [System.IO.WindowsRuntimeStreamExtensions]::AsRandomAccessStream($ms)
$decoder = Await ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($ras)) ([Windows.Graphics.Imaging.BitmapDecoder])
$bmp = Await ($decoder.GetSoftwareBitmapAsync()) ([Windows.Graphics.Imaging.SoftwareBitmap])
$lang = New-Object Windows.Globalization.Language 'zh-Hans-CN'
$engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($lang)
if (-not $engine) { $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages() }
if (-not $engine) { throw 'no ocr engine' }
$res = Await ($engine.RecognizeAsync($bmp)) ([Windows.Media.Ocr.OcrResult])

# ============================================================================
# 坑（v1.1.82）：**这个文件必须存成 UTF-8 with BOM**。
# PowerShell 5.1 在没有 BOM 时按系统 ANSI(GBK) 解码脚本，中文全变乱码；脚本不报错，
# 但行为跑偏 —— 实测症状是 ROWS 段一行都不输出（TEXT 段却正常），非常难查。
# 用任何工具改完这个文件，都要确认头三字节是 EF BB BF。
#
# 顺带两个 WinRT 坑：
#  - OcrResult.Lines / OcrLine.Words 是 IReadOnlyList，PowerShell 里 .Count 会做
#    「成员枚举」返回每元素 .Count 组成的数组（全是 1），`-eq 0` 因此判真、
#    整行被 continue 掉。必须先 @() 摊平成普通数组再取 .Count。
#  - 摊平后的数组可以反复遍历；直接对 IReadOnlyList 反复 foreach 在 5.1 上不可靠。
# ============================================================================
$lines = @($res.Lines)
Write-Output '---TEXT---'
foreach ($line in $lines) { Write-Output $line.Text }
Write-Output '---ROWS---'
foreach ($line in $lines) {
  $words = @($line.Words)
  if ($words.Count -eq 0) { continue }
  $x1 = 1e9; $y1 = 1e9; $x2 = -1.0; $y2 = -1.0
  foreach ($word in $words) {
    $r = $word.BoundingRect
    if ($r.X -lt $x1) { $x1 = $r.X }
    if ($r.Y -lt $y1) { $y1 = $r.Y }
    if (($r.X + $r.Width) -gt $x2) { $x2 = $r.X + $r.Width }
    if (($r.Y + $r.Height) -gt $y2) { $y2 = $r.Y + $r.Height }
  }
  $nums = @()
  foreach ($v in @($x1, $y1, ($x2 - $x1), ($y2 - $y1))) {
    # 坐标按放大倍数除回去：上面聚行用的是原图尺度，不除回来阈值就全错了。
    $nums += (([double]$v) / $Scale).ToString('F1', [System.Globalization.CultureInfo]::InvariantCulture)
  }
  # 并排标签（P2-2）：装备界面里两个标签常常画在同一行，OCR 把它们当成一条 OcrLine。
  # 词框和词文本附在**第 5 列内部**，用 0x1E 分隔，绝不新增制表符列 ——
  # Go 侧 SplitN(line, "\t", 5) 的切列逻辑一个字节都不改。
  # 词数 0/1 或任何异常都只输出原 5 列，解析端因此可以整体回退。
  $suffix = ''
  if ($words.Count -ge 2) {
    try {
      $wtxt = @()
      foreach ($w in $words) {
        $wr = $w.BoundingRect
        $vals = @()
        foreach ($v in @($wr.X, $wr.Y, $wr.Width, $wr.Height)) {
          $vals += (([double]$v) / $Scale).ToString('F1', [System.Globalization.CultureInfo]::InvariantCulture)
        }
        $wtxt += 'W:' + ($vals -join ',') + [char]0x1F + $w.Text
      }
      if ($wtxt.Count -ge 2) { $suffix = [char]0x1E + ($wtxt -join [char]0x1E) }
    } catch {}
  }
  Write-Output (($nums -join [char]9) + [char]9 + $line.Text + $suffix)
}
