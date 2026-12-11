Set sh = CreateObject("WScript.Shell")
dir = Left(WScript.ScriptFullName, InStrRev(WScript.ScriptFullName, "\") - 1)
sh.CurrentDirectory = dir
sh.Run """" & dir & "\TarkovLocalMap.exe"" --mobile", 0, False
