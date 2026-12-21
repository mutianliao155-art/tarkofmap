package server

// 健身房 QTE 自动点击（模拟鼠标）的桌面端控制接口。
// 以子进程方式拉起 `exe --gym <leadMs>ms`：子进程在塔科夫窗口前台时读取条带像素、
// 预测碰线时刻并用 SendInput 点左键；退出主程序或点击停止时立即结束子进程。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
)

type gymState struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	running bool
	leadMs  int
	message string
}

var gymCtl = gymState{
	leadMs:  45,
	message: "未启动（切到游戏里的健身房训练界面，再点「开始自动点击」）",
}

func gymSnapshot() map[string]any {
	gymCtl.mu.Lock()
	defer gymCtl.mu.Unlock()
	return map[string]any{
		"running": gymCtl.running,
		"leadMs":  gymCtl.leadMs,
		"message": gymCtl.message,
	}
}

// StopGymProcess terminates the running --gym helper child process, if any.
func StopGymProcess() {
	gymCtl.mu.Lock()
	cmd := gymCtl.cmd
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	gymCtl.cmd = nil
	gymCtl.running = false
	gymCtl.message = "已停止"
	gymCtl.mu.Unlock()
}

// startGymProcess 拉起 `exe --gym <leadMs>ms`。dump=true 时给子进程加上
// TARKOV_GYM_DUMP=1：逐帧把条带 PNG 与全速 index.tsv 落到 exe 目录的 gym-frames\，只用于排障。
func startGymProcess(leadMs int, dump bool) (bool, string) {
	if leadMs < 0 || leadMs > 500 {
		return false, "提前量必须在 0 到 500ms 之间"
	}
	exe, err := os.Executable()
	if err != nil {
		return false, "找不到程序路径：" + err.Error()
	}

	gymCtl.mu.Lock()
	defer gymCtl.mu.Unlock()
	if gymCtl.running {
		return true, fmt.Sprintf("已经在运行中（提前量 %dms）", gymCtl.leadMs)
	}
	cmd := exec.Command(exe, "--gym", fmt.Sprintf("%dms", leadMs))
	if dump {
		cmd.Env = append(os.Environ(), "TARKOV_GYM_DUMP=1")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		gymCtl.message = "启动失败：" + err.Error()
		return false, gymCtl.message
	}
	gymCtl.cmd = cmd
	gymCtl.running = true
	gymCtl.leadMs = leadMs
	gymCtl.message = fmt.Sprintf("自动点击运行中（提前量 %dms，最多 30 分钟；切走游戏窗口会自动停）", leadMs)

	go func(c *exec.Cmd, errBuf *bytes.Buffer) {
		waitErr := c.Wait()
		gymCtl.mu.Lock()
		defer gymCtl.mu.Unlock()
		if gymCtl.cmd != c {
			return
		}
		gymCtl.cmd = nil
		gymCtl.running = false
		if summary := lastNonEmptyLine(errBuf.String()); summary != "" {
			gymCtl.message = summary
			return
		}
		if waitErr != nil {
			gymCtl.message = "本轮已结束（已取消或中断）"
		} else {
			gymCtl.message = "本轮已结束（可再次点「开始自动点击」）"
		}
	}(cmd, &stderr)
	return true, gymCtl.message
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			if len([]rune(line)) > 160 {
				return string([]rune(line)[:160]) + "…"
			}
			return line
		}
	}
	return ""
}

func RegisterGymRoutes(mux *http.ServeMux, env *AppEnv) {
	mux.HandleFunc("GET /gym/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(gymSnapshot())
	})

	mux.HandleFunc("POST /gym/start", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if env.isMobile() {
			http.Error(w, "手机端不能启动", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", http.StatusForbidden)
			return
		}
		var body struct {
			LeadMs *int `json:"leadMs"`
			Dump   bool `json:"dump"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
				http.Error(w, "Invalid body", http.StatusBadRequest)
				return
			}
		}
		lead := 45
		if body.LeadMs != nil {
			lead = *body.LeadMs
		}
		ok, msg := startGymProcess(lead, body.Dump)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"ok":      ok,
			"message": msg,
			"state":   gymSnapshot(),
		})
	})

	mux.HandleFunc("POST /gym/stop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if env.isMobile() {
			http.Error(w, "手机端不能停止", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", http.StatusForbidden)
			return
		}
		StopGymProcess()
		json.NewEncoder(w).Encode(map[string]any{
			"ok":    true,
			"state": gymSnapshot(),
		})
	})
}
