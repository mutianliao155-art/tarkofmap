
$pat = 'dsh|DeepSeek|electron'
Get-CimInstance Win32_Process | Where-Object { $_.Name -match 'node|dsh|DeepSeek|electron|python' } |
  Select-Object ProcessId, Name, CreationDate, @{n='cmd';e={ $_.CommandLine.Substring(0, [Math]::Min(110, $_.CommandLine.Length)) }} |
  Sort-Object CreationDate | Format-Table -AutoSize | Out-String -Width 220
