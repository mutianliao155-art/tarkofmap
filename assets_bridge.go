package main

// assets_bridge.go：根目录到 internal/assets 的薄桥接层。
//
// 为什么要有这一层而不是改 30+ 个调用点：本单只负责把「磁盘优先 + embed 兜底 + 指纹缓存
// + 强 ETag 响应」搬进 internal/，改调用点属于下一批（阶段 2 拆 catalog / mapstate）。
// 这里保留原有包内签名的一行转发，根目录所有既有调用（readCachedJSON / sourceStamp /
// loadLayerFile / serveJSONWithETag …）都不动，单个 commit 的 diff 才审得动。
//
// 包别名 appassets 是必须的：embed.go 里已经有一个 `var assets embed.FS`，
// 直接把子包 import 成 assets 会撞名。
import (
	"net/http"

	appassets "tarkovmap/internal/assets"
)

// assetStore / defaultAssetStore 沿用迁移前的名字：
//   - appenv.go 的 `assets *assetStore` 字段、
//   - phone_opt_test.go 的 `defaultAssetStore.CachedStamp(path)` 断言，
//
// 都不需要跟着改。两份 fs 就是 embed.go 里的 assets（JSON 与底图）与 layerAssets（图层数据）。
type assetStore = appassets.Store

var defaultAssetStore = appassets.NewStore(assets, layerAssets)

// ===== 缓存与指纹 =====

func readCachedJSON(path string) ([]byte, bool) { return defaultAssetStore.ReadCachedJSON(path) }

func sourceStamp(raw []byte) string { return defaultAssetStore.SourceStamp(raw) }

// rawSourceStamp 转发包级函数：它不需要 Store，调用点保持原签名。
func rawSourceStamp(raw []byte) string { return appassets.RawSourceStamp(raw) }

func loadKeys(dir string) []byte { return defaultAssetStore.LoadKeys(dir) }

func loadTasks(dir string) []byte { return defaultAssetStore.LoadTasks(dir) }

func loadLayerFile(dir, name string) []byte { return defaultAssetStore.LoadLayerFile(dir, name) }

// ===== 强 ETag 响应 =====

func serveJSONWithETag(w http.ResponseWriter, r *http.Request, raw []byte) {
	defaultAssetStore.ServeJSONWithETag(w, r, raw)
}

func etagMatches(header, etag string) bool { return appassets.ETagMatches(header, etag) }
