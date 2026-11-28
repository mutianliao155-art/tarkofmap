
$app = Get-CimInstance Win32_Process -Filter "Name='TarkovLocalMap.exe'"
foreach ($p in $app) {
  $parent = Get-CimInstance Win32_Process -Filter ("ProcessId=" + $p.ParentProcessId) -ErrorAction SilentlyContinue
  "APP pid=$($p.ProcessId) ppid=$($p.ParentProcessId) cmd=$($p.CommandLine)"
  if ($parent) { "  PARENT name=$($parent.Name) cmd=$($parent.CommandLine)" }
  $gp = if ($parent) { Get-CimInstance Win32_Process -Filter ("ProcessId=" + $parent.ParentProcessId) -ErrorAction SilentlyContinue }
  if ($gp) { "  GRANDPARENT name=$($gp.Name) cmd=$($gp.CommandLine)" }
}
"--- recent procs"
Get-CimInstance Win32_Process | Where-Object { $_.CreationDate -gt (Get-Date).AddMinutes(-6) } |
  Sort-Object CreationDate | ForEach-Object { "{0:HH:mm:ss} {1} pid={2} ppid={3} {4}" -f $_.CreationDate, $_.Name, $_.ProcessId, $_.ParentProcessId, ($_.CommandLine -replace '\s+',' ').Substring(0, [Math]::Min(90, ($_.CommandLine -replace '\s+',' ').Length)) }
