package mapstate

// 截图目录解析的确定性单测（清单 05）。
//
// 判据刻意不碰本机任何真实盘符：文档目录探测函数与「目录是否存在」都由用例注入，
// 于是「文档被重定向到 E 盘」「D 盘有历史目录 / 没有」「配置文件带 BOM」这些现场
// 都能在 t.TempDir() 里复现，不会因为跑测试的机器不同而换答案。

import (
	"os"
	"path/filepath"
	"testing"
)

// withDocuments 把 DetectDocumentsFolder 换成一个假的探测器，用例结束后还原。
func withDocuments(t *testing.T, dir string, err error) {
	t.Helper()
	prev := DetectDocumentsFolder
	DetectDocumentsFolder = func() (string, error) { return dir, err }
	t.Cleanup(func() { DetectDocumentsFolder = prev })
}

// fakeExists 构造一个「只有这些路径算存在」的存在性判断，避免用例依赖真实盘符。
func fakeExists(paths ...string) func(string) bool {
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		set[p] = true
	}
	return func(path string) bool { return set[path] }
}

// gameShotsUnder 拼出「文档目录 → 游戏截图目录」的期望路径。
func gameShotsUnder(docs string) string {
	return filepath.Join(docs, gameShotDir, gameShotSub)
}

// TestResolveShotFolderPrecedence 锁住优先级：命令行 > 配置文件 > 自动探测。
func TestResolveShotFolderPrecedence(t *testing.T) {
	exeDir := t.TempDir()
	docs := filepath.Join(t.TempDir(), "重定向后的文档")
	cliDir := filepath.Join(t.TempDir(), "命令行截图")
	cfgDir := filepath.Join(t.TempDir(), "配置文件截图")

	// 三条来源同时可用（配置文件也在、文档目录下的游戏截图目录也存在）：
	// 必须选命令行那个，且来源可读。
	if err := os.WriteFile(filepath.Join(exeDir, "screenshots-folder.txt"), []byte(cfgDir), 0o644); err != nil {
		t.Fatal(err)
	}
	target := gameShotsUnder(docs)

	resolved, err := resolveShotFolder(exeDir, []string{cliDir}, func() (string, error) { return docs, nil },
		fakeExists(target, legacyShotFolder, cfgDir, cliDir))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if resolved.Path != cliDir {
		t.Fatalf("命令行参数必须最高优先：想要 %q，拿到 %q", cliDir, resolved.Path)
	}
	if resolved.Source != ShotSourceArg {
		t.Fatalf("来源应记成命令行，实际 %q", resolved.Source)
	}
}

// TestResolveShotFolderConfigBeatsDetect 配置文件优先于自动探测，且 BOM / 首尾空白要去掉。
func TestResolveShotFolderConfigBeatsDetect(t *testing.T) {
	exeDir := t.TempDir()
	docs := filepath.Join(t.TempDir(), "文档")
	cfgDir := filepath.Join(t.TempDir(), "配置里的截图目录")

	body := "\uFEFF  " + cfgDir + "  \r\n"
	if err := os.WriteFile(filepath.Join(exeDir, "screenshots-folder.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	target := gameShotsUnder(docs)
	resolved, err := resolveShotFolder(exeDir, nil, func() (string, error) { return docs, nil },
		fakeExists(target))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if resolved.Path != cfgDir {
		t.Fatalf("配置文件的路径应去掉 BOM 与首尾空白：想要 %q，拿到 %q", cfgDir, resolved.Path)
	}
	if resolved.Source != ShotSourceConfig {
		t.Fatalf("来源应记成配置文件，实际 %q", resolved.Source)
	}
}

// TestResolveShotFolderDetectsRedirectedDocuments 是清单 05 的核心判据：
// 「文档」被重定向到别的盘时，必须跟着系统实际文档目录走，而不是猜 C 盘。
func TestResolveShotFolderDetectsRedirectedDocuments(t *testing.T) {
	exeDir := t.TempDir()
	// 模拟用户把「文档」重定向到 E 盘：这个目录在临时目录里，但它代表的就是重定向后的文档。
	docs := filepath.Join(t.TempDir(), "E盘文档")
	target := gameShotsUnder(docs)

	resolved, err := resolveShotFolder(exeDir, nil, func() (string, error) { return docs, nil },
		fakeExists(target))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if resolved.Path != target {
		t.Fatalf("应该用重定向后的文档目录：想要 %q，拿到 %q", target, resolved.Path)
	}
	if resolved.Source != ShotSourceDetect {
		t.Fatalf("来源应记成自动探测，实际 %q", resolved.Source)
	}
}

// TestResolveShotFolderFallsBackToLegacy 文档目录下没有游戏截图、但 D:\TarkovScreenshots 存在时，
// 走兼容回落并如实记来源（不静默换成别的目录）。
func TestResolveShotFolderFallsBackToLegacy(t *testing.T) {
	exeDir := t.TempDir()
	docs := filepath.Join(t.TempDir(), "文档")

	resolved, err := resolveShotFolder(exeDir, nil, func() (string, error) { return docs, nil },
		fakeExists(legacyShotFolder))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if resolved.Path != legacyShotFolder {
		t.Fatalf("应该兼容回落到 %q，拿到 %q", legacyShotFolder, resolved.Path)
	}
	if resolved.Source != ShotSourceCompat {
		t.Fatalf("来源应说清是兼容回落，实际 %q", resolved.Source)
	}
}

// TestResolveShotFolderKeepsExpectedPathWhenNothingExists 两边都不存在时仍给探测到的期望路径，
// 而不是写一个「看起来像」的目录 —— 启动日志会同时记来源，用户能看出该在哪里建目录。
func TestResolveShotFolderKeepsExpectedPathWhenNothingExists(t *testing.T) {
	exeDir := t.TempDir()
	docs := filepath.Join(t.TempDir(), "文档")
	target := gameShotsUnder(docs)

	resolved, err := resolveShotFolder(exeDir, nil, func() (string, error) { return docs, nil },
		fakeExists())
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if resolved.Path != target {
		t.Fatalf("应该返回探测到的期望路径 %q，拿到 %q", target, resolved.Path)
	}
	if resolved.Source != ShotSourceAbsent {
		t.Fatalf("来源应说清目录尚不存在，实际 %q", resolved.Source)
	}
}

// TestResolveShotFolderWithoutDocuments 连文档目录都探测不到时回落到历史路径，且来源点明。
func TestResolveShotFolderWithoutDocuments(t *testing.T) {
	exeDir := t.TempDir()
	resolved, err := resolveShotFolder(exeDir, nil, func() (string, error) { return "", errNoDocuments },
		fakeExists())
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if resolved.Path != legacyShotFolder {
		t.Fatalf("文档探测失败应回落 %q，拿到 %q", legacyShotFolder, resolved.Path)
	}
	if resolved.Source != ShotSourceNoDocs {
		t.Fatalf("来源应点明文档探测失败，实际 %q", resolved.Source)
	}
}

// TestResolveShotFolderEmptyConfigStaysEmpty 空配置保持原语义：交回空路径，
// 由调用方按「截图目录为空」拒绝启动，绝不悄悄改用探测结果。
func TestResolveShotFolderEmptyConfigStaysEmpty(t *testing.T) {
	exeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(exeDir, "screenshots-folder.txt"), []byte("  \r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(t.TempDir(), "文档")
	resolved, err := resolveShotFolder(exeDir, nil, func() (string, error) { return docs, nil },
		fakeExists(gameShotsUnder(docs)))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if resolved.Path != "" {
		t.Fatalf("空配置必须原样交回空路径，拿到 %q", resolved.Path)
	}
}

// TestResolveShotFolderConfigReadErrorIsFatal 配置文件读不了（不是「不存在」）时必须报错，
// 不能悄悄改用探测目录 —— 与改造前 main.go 的语义一致。
func TestResolveShotFolderConfigReadErrorIsFatal(t *testing.T) {
	exeDir := t.TempDir()
	// 同名目录：os.ReadFile 必然失败，且不是 IsNotExist。
	if err := os.Mkdir(filepath.Join(exeDir, "screenshots-folder.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveShotFolder(exeDir, nil, func() (string, error) { return "", errNoDocuments },
		fakeExists()); err == nil {
		t.Fatal("配置文件读不了时必须把错误交回去，实际吞掉了")
	}
}

// TestResolveScreenshotsFolderUsesInjectedDetector 验证导出的入口真的走可注入的探测器，
// 并且「目录确实存在」用的是真实的 os.Stat（不是注入的那份假判断）。
func TestResolveScreenshotsFolderUsesInjectedDetector(t *testing.T) {
	exeDir := t.TempDir()
	docs := t.TempDir()
	target := gameShotsUnder(docs)
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	withDocuments(t, docs, nil)

	resolved, err := ResolveScreenshotsFolder(exeDir, nil)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if resolved.Path != target {
		t.Fatalf("想要 %q，拿到 %q", target, resolved.Path)
	}
	if resolved.Source != ShotSourceDetect {
		t.Fatalf("来源应记成自动探测，实际 %q", resolved.Source)
	}
}
