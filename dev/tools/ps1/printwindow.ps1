# 抓一个窗口的位图（不要求它在最前）：HWND=<十进制或 0x 句柄> OUT=<输出 png> [TOPMOST=1 顺带置顶]
param()
Add-Type -AssemblyName System.Drawing
Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public class PWin {
  [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr hdc, uint flags);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int cx, int cy, uint flags);
  public struct RECT { public int L, T, R, B; }
}
"@
$hwnd = [IntPtr]([Int64]$env:HWND)
if ($hwnd -eq [IntPtr]::Zero) { throw "HWND 环境变量没设" }
if ($env:TOPMOST -eq "1") {
  # HWND_TOPMOST=-1，不移动不缩放只置顶
  [void][PWin]::SetWindowPos($hwnd, [IntPtr](-1), 0, 0, 0, 0, 0x0001 -bor 0x0002 -bor 0x0040)
  Start-Sleep -Milliseconds 300
}
$r = New-Object PWin+RECT
[void][PWin]::GetWindowRect($hwnd, [ref]$r)
$w = $r.R - $r.L; $h = $r.B - $r.T
$out = if ($env:OUT) { $env:OUT } else { "dev\shots\window.png" }
Write-Output ("hwnd=" + $hwnd + " " + $w + "x" + $h + " -> " + $out)
$bmp = New-Object System.Drawing.Bitmap $w, $h
$g = [System.Drawing.Graphics]::FromImage($bmp)
$hdc = $g.GetHdc()
$ok = [PWin]::PrintWindow($hwnd, $hdc, 2)
$g.ReleaseHdc($hdc)
$dir = Split-Path -Parent $out
if ($dir -and -not (Test-Path $dir)) { New-Item -ItemType Directory -Path $dir | Out-Null }
$bmp.Save((Resolve-Path -LiteralPath (Split-Path -Parent $out)).Path + "\" + (Split-Path -Leaf $out), [System.Drawing.Imaging.ImageFormat]::Png)
Write-Output ("printwindow=" + $ok)
