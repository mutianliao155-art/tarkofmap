package automation

// 火绒一类 HIPS 环境下 os.Remove 会被拦。此时必须留下可执行的批处理，
// 而不是静默失败——之前 POST /shotclean/run 恒定 deleted:0 就是因为静默。
//
// 程序目录由 SetAppDirProvider 注入 t.TempDir()：bat 落点必须在程序目录
// （真实 exe 目录里），测试里就是临时目录。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritePurgeBat(t *testing.T) {
	dir := withTempAppDir(t)

	paths := []string{
		filepath.Join(dir, "a.png"),
		filepath.Join(dir, "带空格 的 名字.png"),
	}
	bat, n := writePurgeBat(paths)
	if n != len(paths) {
		t.Fatalf("期望写 %d 条，实际 %d 条", len(paths), n)
	}
	if bat == "" || !strings.HasSuffix(bat, ".bat") {
		t.Fatalf("bat 路径不对: %q", bat)
	}
	if filepath.Dir(bat) != dir {
		t.Fatalf("bat 必须落在程序目录 %s，实际 %s", dir, bat)
	}

	raw, err := os.ReadFile(bat)
	if err != nil {
		t.Fatalf("读 bat 失败: %v", err)
	}
	body := string(raw)
	for _, p := range paths {
		if !strings.Contains(body, p) {
			t.Fatalf("bat 里缺路径: %s\n---\n%s", p, body)
		}
	}
	if !strings.Contains(body, "@echo off") {
		t.Fatalf("bat 缺 @echo off，双击会刷一屏命令")
	}
	// 每行都必须是 del /f /q + 引号，否则带空格的路径会被拆成两个参数
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, ".png") && !strings.HasPrefix(line, "del /f /q \"") {
			t.Fatalf("del 行格式不对: %s", line)
		}
	}
}

// 路径里带引号或换行时必须整条跳过——那种字符串拼进 bat 会把后面的行变成命令。
func TestWritePurgeBatRejectsBadPaths(t *testing.T) {
	withTempAppDir(t)

	paths := []string{
		`C:\ok\good.png`,
		"C:\\bad\\quo\"te.png",
		"C:\\bad\\new\r\nline.png",
	}
	_, n := writePurgeBat(paths)
	if n != 1 {
		t.Fatalf("应只接受 1 条合法路径，实际 %d", n)
	}
}

// 清单没变时不重写：后台每 20 秒跑一次，反复覆盖可能撞上用户正在双击的文件。
func TestWritePurgeBatIdempotent(t *testing.T) {
	withTempAppDir(t)

	paths := []string{`C:\shots\a.png`}
	bat, _ := writePurgeBat(paths)
	first, _ := os.Stat(bat)

	bat2, n := writePurgeBat(paths)
	if n != 1 || bat2 != bat {
		t.Fatalf("第二次调用的结果不一致: %q %d", bat2, n)
	}
	second, _ := os.Stat(bat)
	if !second.ModTime().Equal(first.ModTime()) {
		t.Fatalf("清单没变却重写了文件")
	}
}

// 没有注入程序目录、又拿不到 os.Executable 时不能 panic，也不能写到当前工作目录。
func TestWritePurgeBatWithoutAppDirIsSafe(t *testing.T) {
	appDirMu.Lock()
	prev := appDir
	appDir = nil
	appDirMu.Unlock()
	t.Cleanup(func() {
		appDirMu.Lock()
		appDir = prev
		appDirMu.Unlock()
	})
	// 未注入时回落 os.Executable() 的目录（测试二进制走这条）；两者都拿不到才返回空。
	bat, n := writePurgeBat([]string{`C:\shots\a.png`})
	if bat == "" || n != 1 {
		t.Fatalf("应当回落到可写目录并写成功，实际 %q %d", bat, n)
	}
	if _, err := os.Stat(bat); err != nil {
		t.Fatalf("bat 没写出来: %v", err)
	}
}
