# 暂存区删除留档 · D:\dsh-tmp\tarkov-cleanup

- 执行时间：2026-12-02 08:0x（Asia/Shanghai）
- 触发：计划提醒 schedule-d033c8e1-5768-4591-a5a1-48201a6413c0
- 来源：2026-12-01 v1.0.9 工作区瘦身时从 `C:\Users\XOS\Desktop\自定义\塔科夫地图` 移出的文件

## 删除前前置校验（全部通过）

| 检查项 | 结果 |
|---|---|
| `GET /app-version` | `{"version":"1.1.52","build":"2026-12-02T00:55"}` |
| `doors.json` | 17,572 B · Dec 1 21:17 |
| `loot.json` | 209,014 B · Dec 1 21:17 |
| `extracts.json` | 23,388 B · Nov 20 00:11 |
| `tasks.json` | 358,304 B · Dec 1 21:17 |
| 运行中进程 | TarkovLocalMap.exe pid 31996，路径指向项目目录，命令行不引用暂存区 |
| 项目 `backup/` | 61 个 exe + `maps-before-yx/`，未触碰 |

## 暂存区内容（删除前快照）

- 总大小：**1.6 GB**
- 顶层条目：**94**（60 个 `TarkovLocalMap.exe.<时间戳>` / `A.exe` `B.exe` `C.exe` 备份，34 个文件+5 个目录）

子目录占用：

| 目录 | 大小 | 内容 |
|---|---|---|
| `dev-bulk` | 127 MB | `archive` / `shots` / `sources`（dev 原始素材与历史打包） |
| `backup-sub` | 20 MB | `data` / `exe` / README 与 syso 的旧副本 |
| `webview2-data` | 14 MB | 旧 WebView2 用户数据（EBWebView） |
| `webview2-mini-data` | 7.4 MB | 旧小地图 WebView2 用户数据 |
| `build-junk` | 520 KB | 构建中间产物 |
| `shots` | 0 | 空 |

顶层散落文件（非 exe）：`.diagrun.log`、`app.log.prev`、`app.log.prev_193912`、`app.prev.log`、`app.prev2.log`、
`extracts.json.bak-coopfix` / `-eftarkov` / `-eftarkov-add` / `-enrich` / `-merge`、`go.zip`、`mingit.zip`、
`mini_window.go.bak`、`mini_window.go.bak-235459`、`ui_windows.go.bak`、`ui_windows.go.bak-000021`、
`nohup.out`、`tmp_patch.py` / `2` / `3`、`tasks-selected.json.*.bak`（8 个）。

## 结论

项目本体与覆盖层数据完好，暂存区内无 `.git`、无被运行进程占用的目录，按计划整目录删除。
项目目录与 `backup/` 内保留的 exe 未做任何改动。
