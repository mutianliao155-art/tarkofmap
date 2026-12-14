//go:build !windows

package mapstate

// 非 Windows 上没有 Known Folder 这套东西（本程序只出 Windows 包，这里只为
// `go vet ./...` 与跨平台构建能过）：直接从 $HOME 猜一个 Documents。

import (
	"os"
	"path/filepath"
)

func detectDocumentsFolder() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errNoDocuments
	}
	path := filepath.Join(home, "Documents")
	if !dirExists(path) {
		return "", errNoDocuments
	}
	return path, nil
}
