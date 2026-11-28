
Add-Type -AssemblyName System.Runtime.WindowsRuntime | Out-Null
$null = [Windows.Storage.StorageFile, Windows.Foundation, ContentType=WindowsRuntime]
$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1' })[0]
$op = [Windows.Storage.StorageFile]::GetFileFromPathAsync('C:\Windows\win.ini')
$task = $asTask.MakeGenericMethod([Windows.Storage.StorageFile]).Invoke($null, @($op))
try { $null = $task.Wait(-1) } catch { }
if ($task.Exception) {
  $e = $task.Exception
  while ($e.InnerException) { $e = $e.InnerException }
  Write-Output ('EX: ' + $e.GetType().FullName + ' :: ' + $e.Message)
} else { Write-Output 'OK: no exception' }
if ($task.Status) { Write-Output ('STATUS: ' + $task.Status) }
