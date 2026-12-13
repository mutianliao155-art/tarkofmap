# 工作区与运维历史（v1.0.9 起）

工作区瘦身、目录约定、外部进程干扰（黑框）的历史。目录约定本身仍在 `AGENTS.md`，只把过程搬到这里。

已被拆到此处的段落：打游戏时闪的 cmd 黑框、v1.0.9 工作区瘦身（4.0GB → 781MB）。

相关文件：`docs/history/v1.0.9-console-black-frame.md`、`docs/reports/cleanup-20261202-*.md`。

---

## 打游戏时闪的「cmd 黑框」→ `docs/history/v1.0.9-console-black-frame.md`

真凶是 `dafeiyu-astrbot-watchdog` 计划任务（每 2 分钟一次）用了**带控制台的 python.exe**，
不是本程序。修法两处一起改：任务动作换 `pythonw.exe`，脚本 `log()` 判 `sys.stdout is not None and isatty()`。
`conhost.exe --headless` 那种写法不产生可见窗口（判据与排除清单见那个文档）。

## v1.0.9（2026-12-01）：工作区瘦身 + 目录约定

**只清理，不改功能。** 4.0 GB → **781 MB**（-80%），根目录文件从 140+ 降到 99，
git 仓库始终只有 6.8 MB（大目录本来就都在 .gitignore 里，没被误跟踪）。

`dev/` 只剩 `tools/`（204 个脚本，是唯一被 git 跟踪的部分）+ `README.md`；
`dev/shots`、`dev/archive`、`dev/sources`（原始地图素材 63 MB）全部归档出项目 ——
那三个目录本来就在 .gitignore 里，删掉不影响构建（`maps/` 里是已转换好的成品）。

主要动作：
- `.build/gocache` 用 `go clean -cache` 从 **1.7 GB 清到 8 KB**（注意 GOCACHE/GOROOT 必须给 Windows 路径）。
- `backup/` 63 个文件 → 3 个（只留最近 3 个 exe，含当前版本）；`backup/exe`、`backup/data`、
  `backup/*.txt`、`backup/rsrc_*.syso` 等陈旧副本移到暂存区。
- 根目录的 `tarkovmap.exe~`、`tarkovmap_dbg.exe`、`nohup.out`、`tmp_patch*.py`、`.diagrun.log`、
  四个滚动日志副本（`app.log.prev` 等）、`.bak` 类 Go 源码与数据备份，全部移出。
- `README.txt`、`HANDOFF-任务步骤连线.md`、`quests-gamefile-report.txt` 归入 `docs/`。
- `.build` 里 40 多个 `pt*.py` / 截图 / 一次性消息文本归入暂存区，只留工具链（`go`、`gopath`、`git`、`mod`、`cache`、`tmp`）。
- `.gitignore` 补上 `app.log.*`、`app.prev*.log`、`.diagrun.log`、`tarkovmap.exe~`、`tarkovmap_dbg.exe`、`_probe/`。

**暂存区 `D:\dsh-tmp\tarkov-cleanup\`** 保留了所有移出的文件（约 1.4 GB，含 54 个旧 exe、
dev 的原始素材与历史打包），确认几天没问题后可以整个删掉。

**验证**：出包 v1.0.9 成功（`go vet` / `go test` 均通过，`Subsystem 2 GUI`，pid 5040 起来了），
`/app-version` 返回 1.0.9，`/mini-window/toggle` → `{"open":true}`，`/mini/state` 正常，
`/tasks.json` `/keys.json` `/loot.json` `/doors.json` 全部 200 且字节数未变 —— 说明清理没碰到覆盖层数据。
