import os
D = r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
P = os.path.join(D, "main.go")
s = open(P, encoding="utf-8").read()
T = "\t"

if "floorChoice.Map, floorChoice.Raid, floorChoice.Image" not in s:
    pos = s.index('mux.HandleFunc("POST /manual-map"')
    end = s.index('mapChoice.Unlock()', pos) + len('mapChoice.Unlock()')
    nl = s.index("\n", end)
    ins = "\n" + T*3 + "floorChoice.Lock()" + "\n" + T*3 + 'floorChoice.Map, floorChoice.Raid, floorChoice.Image = "", "", ""' + "\n" + T*3 + "floorChoice.Unlock()"
    s = s[:nl] + ins + s[nl:]

if "manual-floor" not in s:
    anchor = T + 'mux.HandleFunc("/position", func(w http.ResponseWriter, r *http.Request) {'
    body = T + 'mux.HandleFunc("POST /manual-floor", func(w http.ResponseWriter, r *http.Request) {' + "\n" + T*2 + 'if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {' + "\n" + T*3 + 'http.Error(w, "Invalid origin", 403)' + "\n" + T*3 + "return" + "\n" + T*2 + "}" + "\n" + T*2 + 'image := r.URL.Query().Get("id")' + "\n" + T*2 + "activeState.RLock()" + "\n" + T*2 + "mapID, raidID := activeState.Map, activeState.Raid" + "\n" + T*2 + "activeState.RUnlock()" + "\n" + T*2 + 'if image != "" {' + "\n" + T*3 + "m, ok := maps[mapID]" + "\n" + T*3 + "if !ok {" + "\n" + T*4 + 'http.Error(w, "No active map", 400)' + "\n" + T*4 + "return" + "\n" + T*3 + "}" + "\n" + T*3 + "if _, ok := m.floorByImage(image); !ok {" + "\n" + T*4 + 'http.Error(w, "Unknown floor", 400)' + "\n" + T*4 + "return" + "\n" + T*3 + "}" + "\n" + T*2 + "}" + "\n" + T*2 + "floorChoice.Lock()" + "\n" + T*2 + "floorChoice.Map, floorChoice.Raid, floorChoice.Image = mapID, raidID, image" + "\n" + T*2 + "floorChoice.Unlock()" + "\n" + T*2 + "w.WriteHeader(204)" + "\n" + T + "})" + "\n"
    s = s.replace(anchor, body + anchor, 1)

if "manualFloor :=" not in s:
    anchor2 = 'message, logMessage := "", ""'
    pos = s.index(anchor2)
    ins = T*2 + "activeState.Lock()" + "\n" + T*2 + "activeState.Map, activeState.Raid = active.ID, active.Raid" + "\n" + T*2 + "activeState.Unlock()" + "\n" + T*2 + 'manualFloor := ""' + "\n" + T*2 + "if supported {" + "\n" + T*3 + "floorChoice.RLock()" + "\n" + T*3 + 'if floorChoice.Image != "" && floorChoice.Map == active.ID && (floorChoice.Raid == "" || floorChoice.Raid == active.Raid) {' + "\n" + T*4 + "manualFloor = floorChoice.Image" + "\n" + T*3 + "}" + "\n" + T*3 + "floorChoice.RUnlock()" + "\n" + T*3 + 'if manualFloor != "" {' + "\n" + T*4 + "if floor, ok := m.floorByImage(manualFloor); ok {" + "\n" + T*5 + "m.Projection = floor" + "\n" + T*4 + "} else {" + "\n" + T*5 + 'manualFloor = ""' + "\n" + T*4 + "}" + "\n" + T*3 + "}" + "\n" + T*2 + "}" + "\n" + T*2
    s = s[:pos] + ins + s[pos:]

start = s.index('json.NewEncoder(w).Encode(struct {', s.index("manualFloor :="))
tail = '}{position, m, active.ID, message, visiblePath(folder, mobile), visiblePath(logs, mobile), logMessage, manual})'
end = s.index(tail, start) + len(tail)
new_block = 'json.NewEncoder(w).Encode(struct {' + "\n" + T*3 + "Position                                  *Position" + "\n" + T*3 + "Map                                       Map" + "\n" + T*3 + "ID, Error, Folder, Logs, LogError, Manual string" + "\n" + T*3 + "Floor, ManualFloor                        string" + "\n" + T*3 + "Floors                                    []Projection" + "\n" + T*2 + "}{position, m, active.ID, message, visiblePath(folder, mobile), visiblePath(logs, mobile), logMessage, manual, m.Image, manualFloor, m.Floors})"
s = s[:start] + new_block + s[end:]

open(P, "w", encoding="utf-8", newline="\n").write(s)
print("patched", len(s))
