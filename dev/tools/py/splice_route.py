
import pathlib
p = pathlib.Path(r"C:/Users/XOS/Desktop/自定义/塔科夫地图/index.html")
s = p.read_text(encoding="utf-8")
mod = pathlib.Path(r"C:/Users/XOS/Documents/deepseek-harness/default-workspace/route_module.js").read_text(encoding="utf-8")

def sub(anchor, extra, label, before=False):
    global s
    n = s.count(anchor)
    assert n == 1, (label, n)
    s = s.replace(anchor, (extra + anchor) if before else (anchor + extra), 1)

CSS_ANCHOR = ".qpin{position:absolute;transform:translate(-50%,-50%);width:19px;height:19px;border-radius:50%;display:flex;align-items:center;justify-content:center;font:700 11px system-ui,sans-serif;color:#0b1013;border:1px solid #00000099;box-shadow:0 0 6px #0008}" + "\n"
CSS_NEW = """/* ===== 路线规划 ===== */
#routesvg{position:absolute;inset:0;width:100%;height:100%;pointer-events:none;z-index:2}
#routePins{position:absolute;inset:0;pointer-events:none;z-index:3}
.rpin{position:absolute;transform:translate(-50%,-50%) scale(var(--inv,1));min-width:18px;height:18px;padding:0 4px;border-radius:9px;display:flex;align-items:center;justify-content:center;font:700 11px/1 system-ui,sans-serif;color:#062018;background:#7cf7c4;border:1px solid #06201a99;box-shadow:0 0 6px #0008;white-space:nowrap}
.rpin.end{background:#ffd166}
#routepanel{margin:10px 0 0}#routepanel[hidden]{display:none}
#routepanel h2{font-size:12px;color:#8fd8ff;letter-spacing:.06em;margin:0 0 6px;font-weight:600;display:flex;gap:8px;align-items:baseline;flex-wrap:wrap}
#routepanel h2 span{color:#7cf7c4;font-size:11.5px;letter-spacing:0}
#routepanel ol{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:4px;max-height:230px;overflow:auto}
#routepanel li{display:flex;align-items:center;gap:6px;font-size:12.5px;color:#d9ffe6}
#routepanel li b{flex:none;width:19px;height:19px;border-radius:50%;background:#7cf7c4;color:#062018;font:700 11px/19px system-ui,sans-serif;text-align:center}
#routepanel li.start b{background:#9ecbff}
#routepanel li.fin b{background:#ffd166}
#routepanel li .nm{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
#routepanel li .mt{font-variant-numeric:tabular-nums;color:#9fe4ff;flex:none}
#routenote{font-size:11.5px;line-height:1.45;color:#93a9b0;margin:8px 0 0}
#routeacts{display:flex;gap:6px;margin-top:8px}
#routeacts button{font-size:11.5px;padding:3px 9px;border-radius:6px;border:1px solid #35505a;background:#16262e;color:#bfd0d3;cursor:pointer}
#routeacts button:hover{background:#1c3a46}
"""
sub(CSS_ANCHOR, CSS_NEW, "css")

sub(">量距</button>", '<button type="button" id="routebtn" title="按进行中的任务和最近的撤离点规划路线（快捷键 R）">路线</button>', "toolbar")

sub('<div id="questPins" aria-hidden="true"></div>', '<svg id="routesvg" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true"></svg><div id="routePins" aria-hidden="true"></div>', "map")

PANEL = """<section id="routepanel" hidden>
  <h2>路线 <span id="routemeta"></span></h2>
  <ol id="routelist"></ol>
  <p id="routenote"></p>
  <div id="routeacts"><button type="button" id="routeagain">重新规划</button><button type="button" id="routeoff">收起路线</button></div>
</section>
"""
sub('<section id="keys" hidden>', PANEL, "panel", before=True)

sub("  else if (key === 'n') document.querySelector('#minimap').click();\n",
    "  else if (key === 'r') document.querySelector('#routebtn').click();\n", "key")

sub("  updateTrack(position);\n  renderNearby();\n  drawOverlay();\n}",
    "  routeTick();\n}",
    "render")

sub("function commitTasks() {\n  taskSig = '';\n  persistTasks();\n  renderTasks();\n",
    "  routeTickSoon();\n", "commit")

sub("\nrefresh();\nif (location.hostname === '127.0.0.1') {", "\n" + mod + "\nrefresh();\nif (location.hostname === '127.0.0.1') {", "module")

p.write_text(s, encoding="utf-8")
print("ok lines", s.count("\n"))
