package server

// 显示器伽马的接口（T12 从根目录迁入本包）。
// 桌面端能读能改；手机端只读——它改的是桌面那台机器的显示器查找表，
// 手机上点一下只会把别人的屏幕变亮，没有意义。

import (
	"encoding/json"
	"net/http"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/winos"
)

func RegisterGammaRoutes(mux *http.ServeMux, env *AppEnv) {
	mux.HandleFunc("/gamma", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(winos.GammaSnapshot())
	})

	mux.HandleFunc("POST /gamma/apply", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if env.isMobile() {
			http.Error(w, "手机端不能改", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		var body struct {
			Preset string             `json:"preset"`
			Params *winos.GammaParams `json:"params"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12))
		if err := decoder.Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		var ok bool
		var message string
		switch {
		case body.Preset != "":
			ok, message = winos.GammaApplyPreset(body.Preset)
		case body.Params != nil:
			ok, message = winos.GammaApplyParams(*body.Params)
		default:
			http.Error(w, "preset 和 params 至少给一个", 400)
			return
		}
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
		}
		json.NewEncoder(w).Encode(struct {
			OK      bool           `json:"ok"`
			Message string         `json:"message"`
			State   map[string]any `json:"state"`
		}{ok, message, winos.GammaSnapshot()})
	})

	mux.HandleFunc("POST /gamma/reset", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if env.isMobile() {
			http.Error(w, "手机端不能改", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		winos.GammaReset()
		json.NewEncoder(w).Encode(winos.GammaSnapshot())
	})

	// 旧的 POST /gamma/hotkey（只改总开关）已删除：它和 POST /hotkeys 的 `enable` 分支
	// 写的是同一个总开关（internal/winos 的 hotkeys 状态），前端也只有一处调用。
	// 留着就是两个入口一个值。

	// ---- 全局快捷键（动作 × 组合键） ----
	// GET 回整张表 + 冲突提示；POST 改一条或整体还原；GET 也能直接给页面渲染用。
	mux.HandleFunc("/hotkeys", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(map[string]any{
				// 总开关的状态住在 internal/winos，加锁读写那边收在两个导出函数里。
				"enabled":   winos.HotkeysEnabled(),
				"actions":   winos.HotkeySnapshot(),
				"conflicts": winos.HotkeyConflicts(),
				"file":      winos.HotkeyPath(),
			})
		case http.MethodPost:
			if env.isMobile() {
				http.Error(w, "手机端不能改", http.StatusForbidden)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			var body struct {
				ID     string             `json:"id"`
				Ctrl   bool               `json:"ctrl"`
				Alt    bool               `json:"alt"`
				Shift  bool               `json:"shift"`
				Key    string             `json:"key"`
				Enable *bool              `json:"enable"`
				Reset  bool               `json:"reset"`
				Combo  *winos.HotkeyCombo `json:"combo"`
			}
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12))
			if err := decoder.Decode(&body); err != nil {
				http.Error(w, "Invalid body", 400)
				return
			}
			// 总开关走这条动作：enable 有值就只改总开关，不动绑定。
			if body.Enable != nil {
				winos.SetHotkeysEnabled(*body.Enable)
				fsutil.LogEvent("gamma: hotkeys=%v", *body.Enable)
			}
			if body.Reset {
				winos.ResetHotkeys()
				fsutil.LogEvent("hotkeys: reset to defaults")
			}
			if body.ID != "" {
				combo := winos.HotkeyCombo{Ctrl: body.Ctrl, Alt: body.Alt, Shift: body.Shift, Key: body.Key}
				if body.Combo != nil {
					combo = *body.Combo
				}
				if err := winos.SetHotkey(body.ID, combo); err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				fsutil.LogEvent("hotkeys: %s = %s", body.ID, combo.Label())
			}
			// 回包必须带 enabled：前端是 `data = Object.assign(data, body)` 后重渲染，
			// 少了这个字段，勾选框会按旧值弹回去（表现为「点了没反应」，其实后端已经改了）。
			json.NewEncoder(w).Encode(map[string]any{
				"ok":        true,
				"enabled":   winos.HotkeysEnabled(),
				"actions":   winos.HotkeySnapshot(),
				"conflicts": winos.HotkeyConflicts(),
			})
		default:
			http.Error(w, "Method not allowed", 405)
		}
	})
}
