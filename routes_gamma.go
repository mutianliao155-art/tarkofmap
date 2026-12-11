package main

// 显示器伽马的接口。
// 桌面端能读能改；手机端只读——它改的是桌面那台机器的显示器查找表，
// 手机上点一下只会把别人的屏幕变亮，没有意义。

import (
	"encoding/json"
	"net/http"
)

func registerGammaRoutes(mux *http.ServeMux, env *appEnv) {
	mux.HandleFunc("/gamma", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(gammaSnapshot())
	})

	mux.HandleFunc("POST /gamma/apply", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if env.mobile {
			http.Error(w, "手机端不能改", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		var body struct {
			Preset string       `json:"preset"`
			Params *gammaParams `json:"params"`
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
			ok, message = gammaApplyPreset(body.Preset)
		case body.Params != nil:
			ok, message = gammaApplyParams(*body.Params)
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
		}{ok, message, gammaSnapshot()})
	})

	mux.HandleFunc("POST /gamma/reset", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if env.mobile {
			http.Error(w, "手机端不能改", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		gammaReset()
		json.NewEncoder(w).Encode(gammaSnapshot())
	})

	// 旧的 POST /gamma/hotkey（只改总开关）已删除：它和 POST /hotkeys 的 `enable` 分支
	// 写的是同一个 gammaState.hotkeys，前端也只有一处调用。留着就是两个入口一个值。

	// ---- 全局快捷键（动作 × 组合键） ----
	// GET 回整张表 + 冲突提示；POST 改一条或整体还原；GET 也能直接给页面渲染用。
	mux.HandleFunc("/hotkeys", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.Method {
		case http.MethodGet:
			gammaState.Lock()
			enabled := gammaState.hotkeys
			gammaState.Unlock()
			json.NewEncoder(w).Encode(map[string]any{
				"enabled":   enabled,
				"actions":   hotkeySnapshot(),
				"conflicts": hotkeyConflicts(),
				"file":      hotkeyPath(),
			})
		case http.MethodPost:
			if env.mobile {
				http.Error(w, "手机端不能改", http.StatusForbidden)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			var body struct {
				ID     string      `json:"id"`
				Ctrl   bool        `json:"ctrl"`
				Alt    bool        `json:"alt"`
				Shift  bool        `json:"shift"`
				Key    string      `json:"key"`
				Enable *bool       `json:"enable"`
				Reset  bool        `json:"reset"`
				Combo  *hotkeyCombo `json:"combo"`
			}
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12))
			if err := decoder.Decode(&body); err != nil {
				http.Error(w, "Invalid body", 400)
				return
			}
			// 总开关走这条动作：enable 有值就只改总开关，不动绑定。
			if body.Enable != nil {
				gammaState.Lock()
				gammaState.hotkeys = *body.Enable
				gammaState.Unlock()
				saveGammaState()
				logEvent("gamma: hotkeys=%v", *body.Enable)
			}
			if body.Reset {
				resetHotkeys()
				logEvent("hotkeys: reset to defaults")
			}
			if body.ID != "" {
				combo := hotkeyCombo{Ctrl: body.Ctrl, Alt: body.Alt, Shift: body.Shift, Key: body.Key}
				if body.Combo != nil {
					combo = *body.Combo
				}
				if err := setHotkey(body.ID, combo); err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				logEvent("hotkeys: %s = %s", body.ID, combo.label())
			}
			// 回包必须带 enabled：前端是 `data = Object.assign(data, body)` 后重渲染，
			// 少了这个字段，勾选框会按旧值弹回去（表现为「点了没反应」，其实后端已经改了）。
			gammaState.Lock()
			enabled := gammaState.hotkeys
			gammaState.Unlock()
			json.NewEncoder(w).Encode(map[string]any{
				"ok":        true,
				"enabled":   enabled,
				"actions":   hotkeySnapshot(),
				"conflicts": hotkeyConflicts(),
			})
		default:
			http.Error(w, "Method not allowed", 405)
		}
	})
}