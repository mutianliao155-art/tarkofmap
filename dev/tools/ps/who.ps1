
foreach ($id in 29876, 18192, 13088) {
  $p = Get-CimInstance Win32_Process -Filter ("ProcessId=" + $id) -ErrorAction SilentlyContinue
  if ($p) { "pid=$id name=$($p.Name) created=$($p.CreationDate) cmd=$($p.CommandLine)" }
  else { "pid=$id (gone)" }
  if ($p) {
    $pp = Get-CimInstance Win32_Process -Filter ("ProcessId=" + $p.ParentProcessId) -ErrorAction SilentlyContinue
    if ($pp) { "   parent=$($pp.Name) pid=$($pp.ProcessId) cmd=$($pp.CommandLine.Substring(0,[Math]::Min(120,$pp.CommandLine.Length)))" }
  }
}
