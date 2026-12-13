package mapstate

// 测试装配：本包不再持有 maps embed（maps.json 在仓库根目录，go:embed 只能嵌
// 自己目录及子目录），所以整包测试统一在 TestMain 里把仓库根目录那份
// maps.json 注入一次。
//
// 这一步是必须的，不是「顺手」：CanonicalMapID 要看 maps.json 的键表才能把
// 日志里的 `customs` / `woods` 认成 bigmap / woods，缺了它整条战局解析链
// 会把所有地图名静默丢成空串（看起来像「日志里没有这局」）。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	if raw, err := os.ReadFile(filepath.Join("..", "..", "maps.json")); err == nil {
		if loaded, err := LoadMapsJSON(raw); err == nil {
			SetMaps(loaded)
		}
	}
	os.Exit(m.Run())
}
