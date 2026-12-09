package main

// phone.go —— 手机「行动面板」：这趟带什么 / 做什么 / 刚拿到的留不留。
//
// 设计前提（别改回去）：
//   1. 手机不显示地图，只显示「要拿什么、拿到的东西留不留」。地图还在桌面端和手机地图页。
//   2. 判定逻辑只在 Go 里写一份（phoneJudge），前端只负责画。前端自己算一套必然会和这里分叉。
//   3. 截图识别走「读字」这条路：能读到物品名的界面（改装、交易、查看物品）都认；
//      背包格子只画图标不写名字，所以「刚拿到什么」的主路径是点清单里的「＋1」。
//      不认图标 —— item-icons 那 4992 张要网格定位 + 相似品区分，误判代价是「把要用的东西扔了」。
//   4. 第一次扫描只建基线、不报「刚拿到」，否则每局开头都会刷一百条你身上已经穿着的装备。

// 拆分后的职责索引（纯结构搬移，业务逻辑一个字都没改；找实现按下面这张表进）：
//
//   phone_items.go  物品索引与名字归一化：phoneBuildItemIndex / normPhoneName / phoneNameNorm
//   phone_judge.go  唯一判定入口 phoneJudge / phoneJudgeWithCtx，以及 moneyText
//   phone_loot.go   phone-loot.json 读写、持锁的 updatePhoneLoot、ensurePhoneRaid
//   phone_snap.go   槽位识别、phoneSnap、多档 OCR（ocrRowsMulti / mergeOCRRowScales）、ingestPhoneRows
//   phone_board.go  面板类型、攻略/任务/钥匙/目标语义解析、buildPhoneBoard
//   phone_picks.go  phonePick* 与 buildPhonePicks、phoneFindItems
//   phone_adb.go    phonePanelURL、phoneAdb、phoneDevices、phoneOpenOnDevice
//
// 判定逻辑仍然只有一份（phoneJudge / phoneJudgeWithCtx），前端只负责画。
