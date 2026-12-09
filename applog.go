package main

// app.log：记下启动、退出和致命错误。
// windowsgui 版本没有控制台，进程要是自己退了，事后只能靠这个文件知道为什么。
import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var appLogMu sync.Mutex

// appLogPath 返回程序目录下的 app.log；exeFolder 还没算出来时现算一次。
func appLogPath() string {
	dir := exeFolder
	if dir == "" {
		if exe, err := os.Executable(); err == nil {
			dir = filepath.Dir(exe)
		}
	}
	return filepath.Join(dir, "app.log")
}

// truncateTail 保留尾部约 keep 字节，但只在换行处切。
// 直接按字节切会把 UTF-8 汉字劈成半个字符，截断后的第一行永远是乱码，
// 而乱码正好出现在最该看的位置（上一次崩溃前后几行）。
func truncateTail(data []byte, keep int) []byte {
	if len(data) <= keep {
		return data
	}
	cut := len(data) - keep
	if i := bytes.IndexByte(data[cut:], '\n'); i >= 0 {
		return data[cut+i+1:]
	}
	return data[cut:]
}

// logEvent 追加一行日志；超过 256 KB 先截到后 64 KB，免得无限长。
func logEvent(format string, a ...any) {
	appLogMu.Lock()
	defer appLogMu.Unlock()
	path := appLogPath()
	if fi, err := os.Stat(path); err == nil && fi.Size() > 256*1024 {
		if data, err := os.ReadFile(path); err == nil {
			_ = os.WriteFile(path, truncateTail(data, 64*1024), 0o644)
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	msg := fmt.Sprintf(format, a...)
	line := time.Now().Format("2006-01-02 15:04:05") + " [" + fmt.Sprint(os.Getpid()) + "] " + msg + "\n"
	_, _ = f.WriteString(line)
}

// appLogf 是「往 app.log 记一行」的显式别名。调用方写 appLogf 只是把意图写在名字上：
// 记日志，不弹框、不中断调用方的主流程。实现在 logEvent 一处，别在旁边再造第二份写文件的代码。
func appLogf(format string, a ...any) {
	logEvent(format, a...)
}

// startHeartbeat 每分钟记一行 alive；进程要是突然没了，最后一行的时间就是死掉的时刻。
func startHeartbeat() {
	go func() {
		for {
			time.Sleep(60 * time.Second)
			logEvent("alive")
		}
	}()
}
