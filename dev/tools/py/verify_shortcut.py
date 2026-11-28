import io
ps = r"""$ErrorActionPreference = 'Stop'
$lnk = 'D:\Users\XOS\Desktop\塔科夫地图.lnk'
$ws = New-Object -ComObject WScript.Shell
$s = $ws.CreateShortcut($lnk)
Write-Output ('Target=' + $s.TargetPath)
Write-Output ('Work=' + $s.WorkingDirectory)
Write-Output ('Icon=' + $s.IconLocation)
Write-Output ('TargetExists=' + (Test-Path -LiteralPath $s.TargetPath))
Write-Output ('IconExists=' + (Test-Path -LiteralPath ($s.IconLocation -replace ',0$', '')))
Write-Output ('Size=' + (Get-Item -LiteralPath $lnk).Length)
"""
with io.open('.build/verify_shortcut.ps1', 'w', encoding='utf-8-sig', newline='\r\n') as f:
    f.write(ps)
print('ok')
