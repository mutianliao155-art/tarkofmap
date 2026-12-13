package automation

// 火绒 6.0 的 HIPS 把这条进程树关进了「只许写自己 exe 所在目录」的笼子。
// 实测（2026-12-06）在这台机器上，凡是从 TarkovLocalMap.exe 起的进程，下面全部 Access is denied：
//   os.Remove / os.Create / os.Truncate / os.Rename（跨盘）
//   exec.Command("cmd.exe","/c","del")            → 拒绝访问
//   exec.Command("powershell","-Command","Remove-Item") → 拒绝访问
//   exec.Command("robocopy","...","/MOV")         → exit 16
//   shell32!SHFileOperation（回收站）              → r=120
//   shell32!ShellExecuteW("cmd.exe","/c",bat)     → r=2（被 hook 成「找不到文件」）
//   exec.Command("explorer.exe", bat)             → 进程起来但 bat 不执行
//   exec.Command("schtasks","/Create",...)        → 拒绝访问（写 System32\Tasks 被拦）
// 允许的只有：写自己的 exe 目录、写它下面的子目录。
//
// 所以自动删除在这台机器上做不到，硬绕只会写出一堆一次性 hack。真正可行的通道是
// **用户双击**：父进程变成 explorer.exe，脱离被管的树，del 正常（已实测）。
// 程序能做的是把「该删哪些」算准，写成 bat 放在自己目录，让用户点一下。
//
// 这条路对没装 HIPS 的机器没有副作用：os.Remove 本来就能删，bat 根本不会生成。

import (
	"os"
	"path/filepath"
	"strings"
)

const purgeBatName = "清理截图.bat"

// purgeBatPath 返回 bat 的落点。必须在程序自己的目录——只有这里写得进去。
func purgeBatPath() string {
	dir := appDirValue()
	if dir == "" {
		if exe, err := os.Executable(); err == nil {
			dir = filepath.Dir(exe)
		}
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, purgeBatName)
}

// writePurgeBat 把删不掉的绝对路径写成批处理。返回 bat 路径与真正写进去的条数。
//
// 用相对路径调 del 再切盘，比一串绝对路径快得多、也不会因为 32 个文件就撞命令行长度上限；
// 但文件分散在截图目录一处，所以直接用绝对路径 + for 循环最稳。
// 每行都带 /f /q：截图不是只读、也不需要确认。
func writePurgeBat(paths []string) (string, int) {
	bat := purgeBatPath()
	if bat == "" || len(paths) == 0 {
		return "", 0
	}

	var b strings.Builder
	b.WriteString("@echo off\r\n")
	b.WriteString("chcp 65001 >nul\r\n")
	b.WriteString("echo 正在清理自动截图，请稍候...\r\n")
	n := 0
	for _, p := range paths {
		if p == "" || strings.ContainsAny(p, "\r\n\"") {
			continue // 路径里有引号或换行说明数据坏了，宁可不删
		}
		b.WriteString("del /f /q \"")
		b.WriteString(p)
		b.WriteString("\"\r\n")
		n++
	}
	b.WriteString("echo.\r\n")
	b.WriteString("echo 清理完成。\r\n")
	b.WriteString("timeout /t 3 >nul\r\n")
	// 批处理删掉自己做不到（文件被占用），留着也无害；下次清理会整份覆盖。

	body := []byte(b.String())
	// 后台每 20 秒跑一次，清单没变就别重写——用户可能正要点它，
	// 反复覆盖既浪费 IO，也可能撞上「文件被占用」让这次写入失败。
	if old, err := os.ReadFile(bat); err == nil && string(old) == string(body) {
		return bat, n
	}
	if os.WriteFile(bat, body, 0o644) != nil {
		return "", 0
	}
	return bat, n
}
