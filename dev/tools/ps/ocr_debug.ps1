
param([string]$Path)
Add-Type -AssemblyName System.Runtime.WindowsRuntime | Out-Null
$null = [Windows.Media.Ocr.OcrEngine, Windows.Foundation, ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapDecoder, Windows.Foundation, ContentType=WindowsRuntime]
$null = [Windows.Storage.StorageFile, Windows.Foundation, ContentType=WindowsRuntime]
$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1' })[0]
function Await($op, $t) {
  $task = $asTask.MakeGenericMethod($t).Invoke($null, @($op))
  try { $task.Wait(-1) | Out-Null } catch { Write-Output ('WAITERR: ' + $_.Exception.Message) }
  if ($task.Exception) { Write-Output ('TASKERR: ' + $task.Exception.InnerException.Message) }
  return $task.Result
}
$file = Await ([Windows.Storage.StorageFile]::GetFileFromPathAsync($Path)) ([Windows.Storage.StorageFile])
Write-Output ('FILE: ' + $(if ($file) { $file.Path } else { 'NULL' }))
$stream = Await ($file.OpenAsync([Windows.Storage.FileAccessMode]::Read)) ([Windows.Storage.Streams.IRandomAccessStream])
Write-Output ('STREAM: ' + $(if ($stream) { $stream.Size } else { 'NULL' }))
$decoder = Await ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
Write-Output ('DECODER: ' + $(if ($decoder) { $decoder.PixelWidth.ToString() + 'x' + $decoder.PixelHeight } else { 'NULL' }))
try {
  $op = $decoder.GetSoftwareBitmapAsync()
  Write-Output ('OP: ' + $(if ($op) { $op.GetType().FullName } else { 'NULL' }))
  $bmp = Await $op ([Windows.Graphics.Imaging.SoftwareBitmap])
  Write-Output ('BMP: ' + $(if ($bmp) { $bmp.PixelWidth.ToString() + 'x' + $bmp.PixelHeight } else { 'NULL' }))
} catch { Write-Output ('BMPERR: ' + $_.Exception.Message) }
