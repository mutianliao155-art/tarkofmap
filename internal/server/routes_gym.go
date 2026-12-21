package server

// 健身房只读节拍辅助的桌面端控制接口。
// 以子进程方式拉起 `exe --gym <leadMs>ms`，保持与命令行模式完全一致、
// 零输入注入、零内存读写；退出主程序或点击停止时立即结束子进程。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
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
	leadMs:  150,
	message: "未启动（默认手动点击，不注入任何输入）",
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

func startGymProcess(leadMs int) (bool, string) {
	if leadMs < 0 || leadMs > 1000 {
		return false, "提前量必须在 0 到 1000ms 之间"
	}
	exe, err := os.Executable()
	if err != nil {
		return false, "找不到程序路径：" + err.Error()
	}

	gymCtl.mu.Lock()
	defer gymCtl.mu.Unlock()
	if gymCtl.running {
		return true, fmt.Sprintf("已经在等待中（提前量 %dms）", gymCtl.leadMs)
	}
	cmd := exec.Command(exe, "--gym", fmt.Sprintf("%dms", leadMs))
	if err := cmd.Start(); err != nil {
		gymCtl.message = "启动失败：" + err.Error()
		return false, gymCtl.message
	}
	gymCtl.cmd = cmd
	gymCtl.running = true
	gymCtl.leadMs = leadMs
	gymCtl.message = fmt.Sprintf("等待切回 Escape from Tarkov（无边框窗口，提前量 %dms，45 秒超时）", leadMs)

	go func(c *exec.Cmd) {
		waitErr := c.Wait()
		gymCtl.mu.Lock()
		defer gymCtl.mu.Unlock()
		if gymCtl.cmd != c {
			return
		}
		gymCtl.cmd = nil
		gymCtl.running = false
		if waitErr != nil {
			gymCtl.message = "本轮已结束（已取消或中断）"
		} else {
			gymCtl.message = "本轮已结束（可再次点「开始一轮」）"
		}
	}(cmd)
	return true, gymCtl.message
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
		}
		if r.Body != nil {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
				http.Error(w, "Invalid body", http.StatusBadRequest)
				return
			}
		}
		lead := 150
		if body.LeadMs != nil {
			lead = *body.LeadMs
		}
		ok, msg := startGymProcess(lead)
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
