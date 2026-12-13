package main

// updater_bridge.go 是 internal/updater 与根目录之间的唯一接缝（阶段 3 第一张单）。
//
// 迁移原则仍然是「零签名破坏」：数据更新的全部逻辑（下载、健全性门槛、批量原子落盘、
// 更新闸门）都进了子包，但根目录其余文件（routes_system.go / phone_board.go /
// questlog.go / phone_judge.go …）仍然照旧调 updateStatusSnapshot / tryStartDataUpdate /
// runDataUpdate / mapProjection / tasksFile 这些名字。
//
// 这里只做三件事：
//  1. init() 把「数据换完了要做什么」注入子包 —— 根目录那份 notifyDataUpdated
//     （appenv.go 的 dataHooks）才是真相，子包不 import 根目录；
//  2. 类型别名：updateStatus / taskObjOut / prereqOut / taskOut / tasksFile，
//     让调用点的类型声明一个字都不用改；
//  3. 薄转发函数与共享映射，签名与迁移前逐字一致。

import (
	"tarkovmap/internal/updater"
)

func init() {
	updater.SetOnDataUpdated(notifyDataUpdated)
}

type (
	// updateStatus 是 /update-status 的响应（JSON 字段与迁移前逐字一致）。
	updateStatus = updater.Status

	// 任务数据的共享结构：手机面板（phone_board.go / phone_judge.go / phone_snap.go）
	// 与路由（routes_task.go）一直按这几个名字读写，别名一句顶掉原来那份本地定义。
	taskObjOut = updater.TaskObjOut
	prereqOut  = updater.PrereqOut
	taskOut    = updater.TaskOut
	tasksFile  = updater.TasksFile
)

// dataAlias 是「我们的地图 id → 官方 normalizedName」的对照表。
//
// 两张表只留一份：phone_board.go 的「官方图 id → 我们的图名」也查这张表，
// 复制出第二份迟早分叉（这个仓库已经踩过好几次同源两表）。
var dataAlias = updater.DataAlias

// traderNames 是「官方商人 id → 中文名」的对照表，questlog.go 的日志交任务在用。
var traderNames = updater.TraderNames

// ===== 更新闸门与状态 =====

// updateStatusSnapshot 读一份状态副本给 /update-status。
func updateStatusSnapshot() updateStatus { return updater.StatusSnapshot() }

// tryStartDataUpdate 原子地占用更新闸门（双击时只放行一个协程）。
func tryStartDataUpdate() bool { return updater.TryStart() }

// runDataUpdate 拉数据、重新生成全部图层文件。
func runDataUpdate(dir string) error { return updater.Run(dir) }

// invalidateDataCaches 是「数据变了，进程内的缓存全部作废」的唯一入口。
func invalidateDataCaches() { updater.InvalidateDataCaches() }

// cleanStaleDataTemps 清掉上一次更新崩在中间留下的 .new.<pid> / .bak.<pid>。
func cleanStaleDataTemps(dir string) int { return updater.CleanStaleDataTemps(dir) }

// ===== 地图投影 / 楼层挑选（纯函数） =====

func mapProjection(m Map, x, z float64) (float64, float64) {
	return updater.MapProjection(m, x, z)
}

func insideBase(u, v float64) bool { return updater.InsideBase(u, v) }

func pickFloorImage(m Map, y float64) string { return updater.PickFloorImage(m, y) }

func pickFloorKey(m Map, y float64) string { return updater.PickFloorKey(m, y) }

func pickFloorImageAt(m Map, y, x, z float64) string {
	return updater.PickFloorImageAt(m, y, x, z)
}

func pickFloorKeyAt(m Map, y, x, z float64) string {
	return updater.PickFloorKeyAt(m, y, x, z)
}
