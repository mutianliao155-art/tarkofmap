//go:build windows

package mapstate

// 「系统实际的文档目录」探测（清单 05 的 Windows 实现）。
//
// 三条路依次尝试，任一条成功即返回：
//  1. Shell Known Folder：shell32!SHGetKnownFolderPath(FOLDERID_Documents) ——
//     这是唯一权威答案，用户把「文档」重定向到 D:/E: 盘、或换了 OneDrive 目录时，
//     只有它会跟着改；%USERPROFILE%\Documents 那种拼字符串的做法在这些机器上全是错的。
//  2. 注册表 HKCU\...\Explorer\User Shell Folders 的 Personal（值里可能还带
//     %USERPROFILE% 这类环境变量，取出来要展开）。
//  3. %USERPROFILE%\Documents —— 最保守的回落，至少比硬编码 D 盘靠谱。
//
// 探测失败（三条路都没有）返回空串 + errNoDocuments，由上层去决定回落文案。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// folderIDDocuments 是 FOLDERID_Documents 的 GUID：
// {FDD39AD0-238F-46AF-ADB4-6C85480369C7}。
var folderIDDocuments = syscall.GUID{
	Data1: 0xFDD39AD0,
	Data2: 0x238F,
	Data3: 0x46AF,
	Data4: [8]byte{0xAD, 0xB4, 0x6C, 0x85, 0x48, 0x03, 0x69, 0xC7},
}

var (
	shell32DLL               = syscall.NewLazyDLL("shell32.dll")
	ole32DLL                 = syscall.NewLazyDLL("ole32.dll")
	procSHGetKnownFolderPath = shell32DLL.NewProc("SHGetKnownFolderPath")
	procCoTaskMemFree        = ole32DLL.NewProc("CoTaskMemFree")
)

// knownFolderDocuments 走 Shell Known Folder 取文档目录（自动跟随重定向）。
func knownFolderDocuments() (string, error) {
	var out *uint16
	// 参数：rfid、dwFlags、hToken(0 = 当前用户)、ppszPath。
	ret, _, _ := procSHGetKnownFolderPath.Call(
		uintptr(unsafe.Pointer(&folderIDDocuments)), 0, 0, uintptr(unsafe.Pointer(&out)))
	if ret != 0 || out == nil {
		return "", errNoDocuments
	}
	// 这块内存是 CoTaskMemAlloc 出来的，必须自己还回去（否则每次启动漏一点点）。
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(out)))
	path := strings.TrimSpace(utf16PtrString(out))
	if path == "" {
		return "", errNoDocuments
	}
	return path, nil
}

// utf16PtrString 把 SHGetKnownFolderPath 交回来的 NUL 结尾宽字符串读成 Go 字符串。
//
// 不用 syscall.UTF16PtrToString：本仓库钉的 Go 工具链（.build/go）里没有这个导出，
// 而且手写一遍也就十几行，还顺手挡住了「指针是 nil / 字符串超长」两种情况。
func utf16PtrString(p *uint16) string {
	if p == nil {
		return ""
	}
	// 上限 4096 个字符：Known Folder 的路径长度远小于这个数，
	// 定一个上限是为了防止异常指针把进程读崩。
	const limit = 4096
	buf := make([]uint16, 0, 64)
	for i := 0; i < limit; i++ {
		c := *(*uint16)(unsafe.Pointer(uintptr(unsafe.Pointer(p)) + uintptr(i)*unsafe.Sizeof(*p)))
		if c == 0 {
			break
		}
		buf = append(buf, c)
	}
	return syscall.UTF16ToString(buf)
}

// registryDocuments 读 HKCU 的 User Shell Folders\Personal（文档目录重定向也写在这里）。
//
// 用 reg.exe 而不是自己开 RegOpenKeyEx：与 LogsFolder 查 InstallLocation 同一套路，
// 而且能直接复用 hideConsole（GUI 子系统下不能弹黑框）。
func registryDocuments() (string, error) {
	out, err := hideConsole(exec.Command("reg.exe", "query",
		`HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders`,
		"/v", "Personal")).Output()
	if err != nil {
		return "", errNoDocuments
	}
	for _, line := range strings.Split(string(out), "\n") {
		// 值类型可能是 REG_SZ 或 REG_EXPAND_SZ（后者带 %USERPROFILE%）。
		// reg.exe 的输出是「    Personal    REG_EXPAND_SZ    %USERPROFILE%\Documents」，
		// 先把值名与类型切掉，剩下的整段（可能含空格）才是路径。
		idx := strings.Index(line, "REG_")
		if idx < 0 {
			continue
		}
		rest := line[idx:]
		sp := strings.IndexAny(rest, " \t")
		if sp < 0 {
			continue
		}
		path := strings.Trim(strings.TrimSpace(rest[sp:]), `"`)
		// ExpandEnv 只认 %VAR% 里的**已存在**变量；USERPROFILE 一定有。
		path = strings.TrimSpace(os.ExpandEnv(path))
		if path != "" && !strings.Contains(path, "%") {
			return path, nil
		}
	}
	return "", errNoDocuments
}

// profileDocuments 是最保守的回落：%USERPROFILE%\Documents。
func profileDocuments() (string, error) {
	home := strings.TrimSpace(os.Getenv("USERPROFILE"))
	if home == "" {
		return "", errNoDocuments
	}
	path := filepath.Join(home, "Documents")
	if !dirExists(path) {
		return "", errNoDocuments
	}
	return path, nil
}

// detectDocumentsFolder 是 DetectDocumentsFolder 的生产实现。
func detectDocumentsFolder() (string, error) {
	if path, err := knownFolderDocuments(); err == nil && dirExists(path) {
		return path, nil
	}
	if path, err := registryDocuments(); err == nil && dirExists(path) {
		return path, nil
	}
	return profileDocuments()
}
