package quest

// 测试装配（internal/quest 的 TestMain）。
//
// 为什么必须有它：本包不持有 embed FS（数据在仓库根目录），也不该 import 根包
//（L2 分层铁律），所以「数据从哪读」只能由测试注入一次：
//
//   - assets.NewStore(os.DirFS("../.."), os.DirFS("../.."))：磁盘优先那一路由各用例传入的
//     dir 决定；「兜底」这一路指向仓库根目录 —— 这正是根包 embed.FS 在测试里的等价物
//     （根包的两份 FS 就是根目录这些 JSON 的编译期快照）。所以「临时目录 + 回落内置数据」
//     的老用例（TestTaskNeedsHideoutFiltered 之类）语义不变。
//   - AppDirProvider 指到 "../.."：运行态文件（hideout-levels.json）按相对路径落到仓库根。
//     hideoutlevels_test.go 的写盘用例会自己再把它指到 t.TempDir()，不污染仓库。
//
// 反过来，这也是「不污染任何文件」的证据：本包没有 go:embed，也没有绝对路径，
// 所有用例要么只读、要么写进 t.TempDir()（见 TestSaveLoadHideoutLevels）。

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"tarkovmap/internal/assets"
)

func TestMain(m *testing.M) {
	// os.DirFS 的静态类型是 fs.FS，这里断成 fs.ReadFileFS（*os.dirFS 实现了 ReadFile）。
	repo, ok := os.DirFS(filepath.Join("..", "..")).(fs.ReadFileFS)
	if !ok {
		panic("os.DirFS 不支持 ReadFile，测试装配失败")
	}
	SetAssetStore(assets.NewStore(repo, repo))
	SetAppDirProvider(func() string { return filepath.Join("..", "..") })
	os.Exit(m.Run())
}
