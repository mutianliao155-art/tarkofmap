# -*- coding: utf-8 -*-
import io
p = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace/deploy2.ps1"
open(p, "w", encoding="utf-8-sig").write("$ErrorActionPreference = 'Stop'\nGet-Process TarkovLocalMap -ErrorAction SilentlyContinue | ForEach-Object { $_.Kill() }\nStart-Sleep -Milliseconds 900\nCopy-Item -LiteralPath 'C:\\Users\\XOS\\Documents\\deepseek-harness\\default-workspace\\.build\\TarkovLocalMap.exe' -Destination 'C:\\Users\\XOS\\Desktop\\自定义\\塔科夫地图\\TarkovLocalMap.exe' -Force\nStart-Process -FilePath 'C:\\Users\\XOS\\Desktop\\自定义\\塔科夫地图\\TarkovLocalMap.exe'\nStart-Sleep -Seconds 2\n$p = Get-Process TarkovLocalMap | Select-Object -First 1\nWrite-Output (\"pid=\" + $p.Id)\nGet-NetTCPConnection -State Listen | Where-Object OwningProcess -eq $p.Id | ForEach-Object { Write-Output ($_.LocalAddress + \":\" + $_.LocalPort) }\n")
print("ok")
