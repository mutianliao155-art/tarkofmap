package mapstate

// 截图目录解析（清单 05）。
//
// 以前这个路径写死在 main.go 的 `const defaultFolder = "D:\\TarkovScreenshots"`：
// 换一台机器、或者用户没在 D 盘建目录联接，程序启动就指向一个不存在的目录 ——
// 位置永远不动、任务扫描一直说「没找到截图」，而启动日志里只写了一句
// 「screenshots D:\TarkovScreenshots」，看不出这是猜的还是配置的。
//
// 现在的优先级严格保持原样：① 命令行位置参数 > ② 程序目录下的 screenshots-folder.txt
// > ③ 自动探测。探测走**系统实际的文档目录**（Windows Known Folder，会自动跟随
// 「文档」被重定向到 D/E 盘的情况），再拼游戏固定的子目录
// `Escape from Tarkov\Screenshots`；只有它不存在时才回落历史硬编码路径。
//
// 无论走哪条路，都把「来源」一起带回去，供启动日志记录实际采用的目录。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// legacyShotFolder 是 v1.3.13 及以前硬编码的默认截图目录，只作兼容回落候选。
const legacyShotFolder = `D:\TarkovScreenshots`

// gameShotSubdir 是游戏在「我的文档」下写截图的固定位置。
const (
	gameShotDir = "Escape from Tarkov"
	gameShotSub = "Screenshots"
)

// 来源文案：进启动日志，出问题时要一眼看出这个路径是怎么来的。
const (
	ShotSourceArg    = "命令行参数"
	ShotSourceConfig = "配置文件 screenshots-folder.txt"
	ShotSourceDetect = "自动探测：系统文档目录（含重定向）"
	ShotSourceCompat = "自动探测：文档目录里没有游戏截图，兼容回落 " + legacyShotFolder
	ShotSourceAbsent = "自动探测：系统文档目录下的期望路径（目录尚不存在）"
	ShotSourceNoDocs = "自动探测：文档目录探测失败，回落 " + legacyShotFolder
)

// ShotFolder 是解析出来的截图目录 + 它的来源。
type ShotFolder struct {
	Path   string
	Source string
}

// DetectDocumentsFolder 是「系统实际文档目录」的探测器。
//
// 生产实现按 Windows Known Folder → 注册表 User Shell Folders → %USERPROFILE%\Documents
// 三条路依次尝试（见 shotfolder_windows.go）；单测直接换掉这个变量，
// 就能在不依赖本机真实盘符的前提下验证「文档目录被重定向」的行为。
var DetectDocumentsFolder = detectDocumentsFolder

// ResolveScreenshotsFolder 解析截图目录：命令行 > screenshots-folder.txt > 自动探测。
//
// exeDir 是程序所在目录（配置文件的落点），cliArgs 是命令行位置参数（已剔掉 `-` 开头的开关）。
// 读配置文件失败（不是「文件不存在」）时把错误原样交回去，由调用方决定拒绝启动 ——
// 与改造前 main.go 的语义一致：读不了配置就绝不悄悄改用别的目录。
//
// 返回空路径表示「显式配置成空」：调用方必须当成错误处理（main.go 会直接 Fatal），
// 绝不能拿空目录去扫描。
func ResolveScreenshotsFolder(exeDir string, cliArgs []string) (ShotFolder, error) {
	return resolveShotFolder(exeDir, cliArgs, DetectDocumentsFolder, dirExists)
}

// resolveShotFolder 是纯函数版：文档目录探测与「目录是否存在」都由调用方注入，
// 所以单测可以在临时目录里跑，不碰本机任何真实盘符。
func resolveShotFolder(exeDir string, cliArgs []string, documents func() (string, error), exists func(string) bool) (ShotFolder, error) {
	// ① 命令行位置参数最高优先：玩家显式给了就用它，绝不被后面的规则覆盖。
	if len(cliArgs) > 0 {
		return ShotFolder{Path: strings.TrimSpace(cliArgs[0]), Source: ShotSourceArg}, nil
	}

	// ② 程序目录下的 screenshots-folder.txt（去掉 UTF-8 BOM 与首尾空白）。
	if exeDir != "" {
		data, err := os.ReadFile(filepath.Join(exeDir, "screenshots-folder.txt"))
		switch {
		case err == nil:
			path := strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))
			// 空配置保持原语义：交回空路径，让调用方按「截图目录为空」拒绝启动。
			return ShotFolder{Path: path, Source: ShotSourceConfig}, nil
		case os.IsNotExist(err):
			// 没有配置文件：继续往下探测。
		default:
			return ShotFolder{}, err
		}
	}

	// ③ 自动探测。<文档>\Escape from Tarkov\Screenshots 优先。
	docs := ""
	if documents != nil {
		if path, err := documents(); err == nil {
			docs = strings.TrimSpace(path)
		}
	}
	if docs == "" {
		// 连文档目录都探测不到（极罕见的精简系统）：给历史路径，但在来源里说清楚。
		return ShotFolder{Path: legacyShotFolder, Source: ShotSourceNoDocs}, nil
	}
	target := filepath.Join(docs, gameShotDir, gameShotSub)
	if exists != nil && exists(target) {
		return ShotFolder{Path: target, Source: ShotSourceDetect}, nil
	}
	if exists != nil && exists(legacyShotFolder) {
		return ShotFolder{Path: legacyShotFolder, Source: ShotSourceCompat}, nil
	}
	// 两边都不存在：仍返回探测到的期望路径，而不是静默换一个「看起来像」的目录。
	// 启动日志会同时记下来源，用户一眼能看出该在哪里建目录。
	return ShotFolder{Path: target, Source: ShotSourceAbsent}, nil
}

// dirExists 判断路径是不是真实存在的目录。空路径一律当成不存在。
func dirExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// errNoDocuments 是探测不到文档目录时的固定错误。
var errNoDocuments = errors.New("documents folder not found")
