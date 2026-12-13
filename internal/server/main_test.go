package server

// 测试装配（internal/server 的 TestMain）。
//
// 为什么必须有它：本包不持有 embed FS（数据在仓库根目录），也不该 import 根包
//（L4 分层铁律），所以「数据从哪读」「运行态文件落在哪」「地图库是谁」只能由测试注入一次：
//
//   - assets.NewStore(os.DirFS("../.."), os.DirFS("../.."))：磁盘优先那一路由各用例传入的
//     dir 决定；「兜底」这一路指向仓库根目录 —— 这正是根包 embed.FS 在测试里的等价物
//     （根包的两份 FS 就是根目录这些 JSON 的编译期快照）。所以「临时目录 + 回落内置数据」
//     的老用例语义不变。
//   - mapstate.SetMaps：读仓库根目录的 maps.json（与根包 init() 同一条加载方式），
//     /position、floorKey、CanonicalMapID 全靠它。
//   - 其余子包（fsutil / automation / quest / phone / winos）在根包 init() 里都拿到了各自
//     的 provider，这里逐个补一遍：**不 import 根包**，只能自己接。
//   - AppDirProvider 指到 "../.."：运行态文件（layers.json / hideout-levels.json /
//     tasks-selected.json）默认落仓库根；会写盘的用例一律自己指到 t.TempDir()，
//     绝不污染仓库根的真实运行态文件（项目红线）。

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"tarkovmap/internal/assets"
	"tarkovmap/internal/automation"
	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/phone"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/updater"
	"tarkovmap/internal/winos"
)

// repoDir 是「仓库根目录」在测试进程里的相对路径（go test 的工作目录就是本包目录）。
var repoDir = filepath.Join("..", "..")

func TestMain(m *testing.M) {
	// os.DirFS 的静态类型是 fs.FS，这里断成 fs.ReadFileFS（*os.dirFS 实现了 ReadFile）。
	repo, ok := os.DirFS(repoDir).(fs.ReadFileFS)
	if !ok {
		panic("os.DirFS 不支持 ReadFile，测试装配失败")
	}
	store := assets.NewStore(repo, repo)
	SetAssetStore(store)
	SetAppDirProvider(func() string { return repoDir })
	SetWebAssets(repo)
	SetAssetsFS(repo)
	SetVersionInfoProvider(func() (string, string, string, string) {
		return "塔科夫本地地图", "0.0.0-test", "test", "v0.0.0-test"
	})

	// 基础设施与领域子包：与根包 init() 的装配逐条对应（只是目录来源换成 repoDir）。
	fsutil.SetAppDirProvider(func() string { return repoDir })
	fsutil.SetHeartbeatStatusProvider(winos.ProbeHeartbeatStatus)
	automation.SetAppDirProvider(func() string { return repoDir })
	automation.SetScanRunningChecker(quest.AllScan.IsRunning)
	quest.SetAssetStore(store)
	quest.SetAppDirProvider(func() string { return repoDir })
	quest.SetOnStateMutated(NotifyStateMutated)
	updater.SetOnDataUpdated(NotifyDataUpdated)
	phone.SetAssetStore(store)
	phone.SetAppDirProvider(func() string { return repoDir })
	// 「数据更新完了 → 攻略图清单作废」这条钩子在根包 main.go 的 init() 里注册；
	// 本包测试自己装一遍（与根包逐条对应），否则 TestInvalidateDataCachesClearsEverything 会假红。
	RegisterDataUpdatedHook(phone.ResetGuideImages)
	winos.SetAppDirProvider(func() string { return repoDir })
	winos.SetVersionLabelProvider(func() string { return "v0.0.0-test" })

	// 地图库：与根包 init() 同一份加载方式（读仓库根目录的 maps.json）。
	// 缺了它 /position 认不出任何图，floorKey / FloorByKey 也全是空。
	if raw, err := os.ReadFile(filepath.Join(repoDir, "maps.json")); err == nil {
		if loaded, err := mapstate.LoadMapsJSON(raw); err == nil {
			mapstate.SetMaps(loaded)
		}
	}
	os.Exit(m.Run())
}

// useTempExeFolder 把「程序目录」指到临时目录并还原（这些用例原本在根目录叫这个名字）。
//
// 为什么要一份一份都改：本包自己的 appDir 与 internal/{fsutil,automation,quest,phone}
// 各自持有一份注入，迁移前它们都是根包 `func() string { return exeFolder }`，
// 改一次变量全部跟着走；这里显式逐个都改，语义与迁移前逐字一致，且用完还原
// （子包之间不互相污染）。少了 fsutil 那一份，app.log 会写到仓库根 —— 那是污染。
func useTempExeFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldDir := appDir()
	oldFsutilDir := fsutil.AppLogPath()
	oldAutomationDir := automation.ShotMarksPath()
	oldQuestDir := quest.AppDir()
	oldPhoneDir := phone.AppDir()
	SetAppDirProvider(func() string { return dir })
	fsutil.SetAppDirProvider(func() string { return dir })
	automation.SetAppDirProvider(func() string { return dir })
	quest.SetAppDirProvider(func() string { return dir })
	phone.SetAppDirProvider(func() string { return dir })
	t.Cleanup(func() {
		SetAppDirProvider(func() string { return oldDir })
		fsutil.SetAppDirProvider(func() string { return filepath.Dir(oldFsutilDir) })
		automation.SetAppDirProvider(func() string { return filepath.Dir(oldAutomationDir) })
		quest.SetAppDirProvider(func() string { return oldQuestDir })
		phone.SetAppDirProvider(func() string { return oldPhoneDir })
	})
	return dir
}

// writeJSON 把一份结构体写进临时目录（夹具用）。
func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
