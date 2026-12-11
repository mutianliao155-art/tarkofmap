# backup/ 目录裁剪留档 · 2026-12-02

- 触发：用户「清理」（承接上一轮 tarkov-cleanup 删除后发现的遗留）
- 目录：`C:\Users\XOS\Desktop\自定义\塔科夫地图\backup\`
- 依据：AGENTS.md「历史 exe 只留最近 3 个，build.ps1 自动写」

## 删除前现状

| 项 | 值 |
|---|---|
| 总大小 | 2.3 GB |
| 文件总数 | 63（61 个 `TarkovLocalMap.exe.<yyyyMMdd-HHmmss>` + `maps-before-yx/` 目录） |
| git 跟踪 | 无（`.gitignore:48` 有 `backup/`） |
| 时间跨度 | 2026-11-30 02:10 → 2026-12-02 00:55 |

## 保留（最新 3 个 exe）

- `TarkovLocalMap.exe.20261202-003853`
- `TarkovLocalMap.exe.20261202-004249`
- `TarkovLocalMap.exe.20261202-005544`

另保留 `maps-before-yx/`（3.3 MB，yx 标记改造前的地图 SVG 原件，10 个 svg）—— 不是 exe 备份，属于可回溯素材。

## 删除结果

按文件名时间戳（`yyyyMMdd-HHmmss`，与文件内容版本严格同序）升序，删掉除最新 3 个以外的全部 exe：

```
deleted: 59
remaining files: 3
  TarkovLocalMap.exe.20261202-003853  45.9 MB
  TarkovLocalMap.exe.20261202-004249  45.9 MB
  TarkovLocalMap.exe.20261202-005544  46 MB
```

`backup/` 2.3 GB → **141 MB**（3 个 exe 138 MB + `maps-before-yx/` 3.3 MB）。

## 根因与修复

`build.ps1:127-133` 只做「部署前把当前 exe 复制到 backup/」，**没有任何裁剪逻辑** ——
所以 AGENTS.md 里「只留最近 3 个」是期望而非事实。本次在备份段之后补了裁剪（`build.ps1:133-141`）：

```powershell
$hist = @(Get-ChildItem -LiteralPath (Split-Path $bak) -Filter 'TarkovLocalMap.exe.*' -File |
          Sort-Object Name)
if ($hist.Count -gt 3) {
    $drop = @($hist)[0..($hist.Count - 4)]
    $drop | Remove-Item -Force
    Write-Host "  已清理旧备份 $($drop.Count) 个，保留最近 3 个"
}
```

- 用 `Name` 排序而不是 `LastWriteTime`：文件名就是构建时间戳，且 `Copy-Item` 保留源文件 mtime，
  两种排序结果一致，但按名字更稳（不依赖文件系统时间戳精度）。
- `-Filter 'TarkovLocalMap.exe.*'` 只匹配 exe 备份，不会碰到 `maps-before-yx/` 目录。
- 边界：`$hist.Count -eq 4` 时 `[0..0]` 删 1 个；`-le 3` 时整段不执行。

## 验证

- `_probe/prune_test.ps1` 在临时目录造 5 个 exe + 1 个非 exe 文件，跑同一段逻辑：
  `before: 5 / dropped: 2 / after: 4`，剩最新 3 个 exe + `maps-before-yx.keep` 未被误删。
- `build.ps1` 语法：`Parser::ParseFile` → `syntax OK`。
  注意该文件原本是 **UTF-8 with BOM**，编辑后 BOM 被去掉会导致 PowerShell 5.1 按 ANSI 读中文注释而报
  `Unexpected token '鏂囦欢'` —— 已用 `UTF8Encoding($true)` 回写恢复 BOM。

## 顺带

`.build/gocache` 4.0 GB → 8 KB（`go clean -cache`，GOCACHE/GOROOT 必须用 Windows 路径）。
项目总体积 5.0 GB → **1006 MB**。
