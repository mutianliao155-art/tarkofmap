# FlashWatch —— 抓"一闪而过的黑框/弹窗"

打游戏时偶尔闪一下 cmd 黑框，肉眼根本来不及看是谁。这个工具常驻在后台，
把**每一个新出现、可见、有实际大小的顶层窗口**连同它的进程名和父进程名记下来。

## 用法

源码位于 `tools/flashwatch.go.txt`。需要时先按需编译到项目目录之外（在项目目录里会被火绒静默拦掉，见文末）：

```powershell
Copy-Item .\tools\flashwatch.go.txt "$env:TEMP\flashwatch.go"
D:\AI\04-开发环境\Go\bin\go.exe build -o "$env:USERPROFILE\Desktop\FlashWatch.exe" "$env:TEMP\flashwatch.go"
```

编译完成后双击生成的 `FlashWatch.exe` 即可，不用管它，去玩游戏。

日志写在 `%LOCALAPPDATA%\FlashWatch\flash-YYYYMMDD.log`（可用环境变量 `FLASHWATCH_DIR` 改），每行一条：

```
00:07:48.227 pid=32352 cmd.exe <- 27912 powershell.exe | cls=ConsoleWindowClass title=[] 993x519 @182,182 known=0 ***CONSOLE***
```

读法：
- `cmd.exe <- 27912 powershell.exe` —— 这个黑框是 cmd.exe，**由 pid 27912 的 powershell 拉起**
- `***CONSOLE***` —— 控制台类窗口（就是你说的"cmd 黑框"）
- `known=1` —— 常见自己人（浏览器、资源管理器、本程序等），`known=0` 才是可疑的
- `pos=x,y` —— 窗口出现在屏幕哪个位置

抓到后把带 `***CONSOLE***` 的那几行发给我，就能定位是哪个软件在后台反复拉控制台。

## 为什么不用 procmon/任务管理器

它们轮询间隔通常在几百毫秒以上，黑框显示一两百毫秒就没了，轮询抓不到。
这里用的是 `SetWinEventHook(EVENT_OBJECT_SHOW)` —— 系统在窗口"显示"那一刻就回调，
不会漏。

## 关掉

任务管理器里结束 `FlashWatch.exe` 即可。它不写注册表、不开机自启。

## 重要：不要在项目目录里启动它

实测这个 exe 在
`D:\AI\02-开发项目\tarkov-map\` 及其子目录下**静默退出**（退出码 0，`main()` 一行都没执行，事件日志查不到）。
最可能是火绒拦的（同目录下别的小程序能跑、同一个文件换目录就能跑），但没有拿到直接证据。
同一个文件放到 `C:\Users\XOS\Desktop\` 就正常跑。

**所以：将编译出的 `FlashWatch.exe` 放到桌面（或任意不含游戏文件的目录）再双击运行。**
