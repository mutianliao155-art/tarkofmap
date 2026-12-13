package phone

// phone.go —— 手机「行动面板」子包（T10）。
//
// 设计前提（别改回去）：
//  1. 手机不显示地图，只显示「要拿什么、拿到的东西留不留」。地图还在桌面端和手机地图页。
//  2. 判定逻辑全仓只有一份（judge.go 的 Judge / JudgeWithCtx），前端只负责画。
//     前端自己算一套必然会和这里分叉。
//  3. 截图识别走「读字」这条路：能读到物品名的界面（改装、交易、查看物品）都认；
//     背包格子只画图标不写名字，所以「刚拿到什么」的主路径是点清单里的「＋1」。
//     不认图标 —— item-icons 那 4992 张要网格定位 + 相似品区分，误判代价是「把要用的东西扔了」。
//  4. 第一次扫描只建基线、不报「刚拿到」，否则每局开头都会刷一百条你身上已经穿着的装备。
//
// 文件职责索引（纯结构搬移，业务逻辑一个字都没改；找实现按下面这张表进）：
//
//	config.go        依赖注入（SetAssetStore / SetAppDirProvider / SetAlertFunc / SetHeaderTimeout）
//	exec_windows.go  包内 hideWindow（CREATE_NO_WINDOW，不设 HideWindow）
//	exec_other.go    非 Windows 的空转发
//	judge.go         唯一判定入口 Judge / JudgeWithCtx，以及 MoneyText
//	loot.go          phone-loot.json 读写、持锁的 UpdateLoot、EnsureRaid
//	snap.go          槽位识别、Scan / SnapCtx、多档 OCR（ocr.RowsMulti）、IngestRows
//	board.go         面板类型、攻略/任务/钥匙/目标语义解析、BuildBoard
//	picks.go         BuildPicks 与 FindItems
//	adb.go           PanelURL / SetPanelURL、AdbPath、Devices、OpenOnDevice
//	mobile.go        端口 + 令牌 + 局域网监听 + 白名单网关
//
// 依赖分层铁律：本包只许 import Go 标准库与 internal/{assets, fsutil, ocr, catalog,
// mapstate, automation, updater, quest}。**严禁** import 根目录、internal/peek 或
// internal/security —— 与根目录之间只有一根方向：root → internal/phone（phone_bridge.go）。
