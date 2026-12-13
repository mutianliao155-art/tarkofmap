package phone

// 测试装配（internal/phone 的 TestMain）。
//
// 为什么必须有它：本包不持有 embed FS（数据在仓库根目录），也不该 import 根包
//（L3 分层铁律），所以「数据从哪读」「运行态文件落在哪」「地图库是谁」只能由测试注入一次：
//
//   - assets.NewStore(os.DirFS("../.."), os.DirFS("../.."))：磁盘优先那一路由调用方传进来的
//     dir 决定；「兜底」这一路指向仓库根目录 —— 这正是根包 embed.FS 在测试里的等价物
//     （根包的两份 FS 就是根目录这些 JSON 的编译期快照）。所以「临时目录 + 回落内置数据」
//     的老用例语义不变。
//   - quest.SetAssetStore / quest.SetAppDirProvider：任务需求索引、藏身处等级、任务点位
//     在 internal/quest，它持有自己那份注入，不跟着本包走。
//   - mapstate.SetMaps：noiseName（把地名/商人名当噪声）读的是 mapstate.Maps()。
//   - AppDirProvider 指到 "../.."：运行态文件（phone-loot.json）默认落仓库根。
//     会写盘的用例一律自己再用 withPhoneLootDir / useTempDir 指到 t.TempDir()，**绝不动**
//     仓库根的真实 phone-loot.json（项目红线）。
//
// 反过来，这也是「不污染任何文件」的证据：本包没有 go:embed，也没有绝对路径，
// 所有用例要么只读、要么写进 t.TempDir()。

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"tarkovmap/internal/assets"
	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/quest"
)

func TestMain(m *testing.M) {
	// os.DirFS 的静态类型是 fs.FS，这里断成 fs.ReadFileFS（*os.dirFS 实现了 ReadFile）。
	repo, ok := os.DirFS(filepath.Join("..", "..")).(fs.ReadFileFS)
	if !ok {
		panic("os.DirFS 不支持 ReadFile，测试装配失败")
	}
	repoDir := filepath.Join("..", "..")
	store := assets.NewStore(repo, repo)
	SetAssetStore(store)
	SetAppDirProvider(func() string { return repoDir })
	quest.SetAssetStore(store)
	quest.SetAppDirProvider(func() string { return repoDir })

	// 地图库：与根包 mapstate_bridge.go 的 init() 同一份加载方式（读仓库根目录的 maps.json）。
	// 缺了它 noiseName 会把「海关」「塔科夫街区」当成真物品名，
	// TestPhoneItemInDescPrefilterMatchesFullScan 这类按全库对账的用例会跟着红。
	if raw, err := os.ReadFile(filepath.Join(repoDir, "maps.json")); err == nil {
		if loaded, err := mapstate.LoadMapsJSON(raw); err == nil {
			mapstate.SetMaps(loaded)
		}
	}
	os.Exit(m.Run())
}

// useTempDir 把「程序目录」指到临时目录，返回该目录。
// 加载器是「磁盘优先、embed 兜底」：临时目录里没放的文件会自动落回内置数据，
// 所以这里既不会读到、也不会写到仓库根的覆盖层。
func useTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	useAppDir(t, dir)
	return dir
}

// useTempExeFolder 是迁移前根目录 hotreload_caches_test.go 里那个名字的等价物：
// 用例直接沿用老名字，语义完全一致（把程序目录指到 t.TempDir()）。
func useTempExeFolder(t *testing.T) string { return useTempDir(t) }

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

// useAppDir 把本包与 internal/quest 的运行态目录一起指到 dir，用例结束再还原。
//
// 为什么要两份都改：物品库、藏身处等级、任务点位、任务物品索引都在 internal/quest，
// 它读自己那份 provider。迁移前这些用例直接改根包 exeFolder —— 根包注入的两个
// provider 都是 `func() string { return exeFolder }`，一次就把所有子包指过去了。
// 这里显式两份都改，语义与迁移前逐字一致，且用完还原（子包之间不互相污染）。
func useAppDir(t *testing.T, dir string) {
	t.Helper()
	oldDir := AppDir()
	oldQuestDir := quest.AppDir()
	SetAppDirProvider(func() string { return dir })
	quest.SetAppDirProvider(func() string { return dir })
	t.Cleanup(func() {
		SetAppDirProvider(func() string { return oldDir })
		quest.SetAppDirProvider(func() string { return oldQuestDir })
	})
}
