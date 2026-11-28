import io
ps = r"""$ErrorActionPreference = 'Stop'
$desk = [Environment]::GetFolderPath('Desktop')
$lnk = Join-Path $desk '塔科夫地图.lnk'
$ws = New-Object -ComObject WScript.Shell
$s = $ws.CreateShortcut($lnk)
$s.TargetPath = 'C:\Users\XOS\Desktop\自定义\塔科夫地图\TarkovLocalMap.exe'
$s.WorkingDirectory = 'C:\Users\XOS\Desktop\自定义\塔科夫地图'
$s.IconLocation = 'C:\Users\XOS\Desktop\自定义\塔科夫地图\TarkovLocalMap.ico,0'
$s.Description = '塔科夫本地地图：自动切图 · 撤离路线 · 最近撤离点'
$s.WindowStyle = 1
$s.Save()
Write-Output ('lnk=' + $lnk)
Write-Output ('exists=' + (Test-Path -LiteralPath $lnk))
"""
with io.open('.build/make_shortcut.ps1', 'w', encoding='utf-8-sig', newline='\r\n') as f:
    f.write(ps)
print('ps1 written', len(ps))
