package server

// 物品库：数据走 RegisterTaskRoutes 的白名单（items.json 优先读程序目录，回落到内嵌），
// 只有图标走外部目录——4992 张 webp 共 41MB，打进 exe 不值得，一张改图还得重编。

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// RegisterItemRoutes 只负责 /item-icons/<文件名> 与 /guide-images/<文件名>。
// http.Dir 自带路径穿越防护（.. 会被拒绝），再加一层后缀校验，只放 webp/png 出去。
func RegisterItemRoutes(mux *http.ServeMux, env *AppEnv) {
	dir := appDir()
	serveImageDir(mux, "/item-icons/", filepath.Join(dir, "item-icons"))
	serveImageDir(mux, "/guide-images/", filepath.Join(dir, "guide-images"))
	_ = env
}

// serveImageDir 把一个外部图片目录挂到 prefix 下。
// http.Dir 自带路径穿越防护（.. 会被拒绝），再加一层后缀校验，只放 webp/png/jpg 出去。
func serveImageDir(mux *http.ServeMux, prefix, dir string) {
	fs := http.StripPrefix(prefix, http.FileServer(http.Dir(dir)))
	mux.HandleFunc(prefix, func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, prefix)
		if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, "/\\") {
			http.NotFound(w, r)
			return
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".webp", ".png", ".jpg", ".jpeg":
		default:
			http.NotFound(w, r)
			return
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=604800")
		fs.ServeHTTP(w, r)
	})
}
