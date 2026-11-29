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

	mux.HandleFunc("POST /gamma/hotkey", func(w http.ResponseWriter, r *http.Request) {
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
			Enabled bool `json:"enabled"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
		if err := decoder.Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		gammaState.Lock()
		gammaState.hotkeys = body.Enabled
		gammaState.Unlock()
		saveGammaState()
		logEvent("gamma: hotkeys=%v", body.Enabled)
		json.NewEncoder(w).Encode(gammaSnapshot())
	})
}