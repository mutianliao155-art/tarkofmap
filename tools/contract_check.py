#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""塔科夫本地地图 · 前端核心契约静态检查（Batch 4.2c）。

    python tools/contract_check.py      # 全 PASS 退出 0；任一不满足打印 FAIL 并退出 1

为什么不用裸子串当判据：
  * `revealTaskCard` 的注释里本来就要写 pointerdown（解释为什么不许挂），
    裸子串会把这条正确注释判成违规 —— 只认 addEventListener('pointerdown') / onpointerdown。
  * `mergeNearSteps` 全文件出现 4 次不代表没漏，必须逐个函数体确认三处都在。
"""
import re
import sys
from pathlib import Path

try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass

ROOT = Path(__file__).resolve().parent.parent
# 前端静态资源已迁到 web/（main.go 的 embed 目录），所有页面脚本/CSS/HTML 都在这里。
WEB = ROOT / "web"
fails = []


def check(name, ok, detail=""):
    if ok:
        print("[PASS] " + name)
    else:
        print("[FAIL] " + name + (("：" + detail) if detail else ""))
        fails.append(name)


def body_of(src, decl):
    """从声明处起按大括号配平取出函数体（注释里的括号也算，但这里足够用）。"""
    i = src.find(decl)
    if i < 0:
        return None
    j = src.find("{", i)
    if j < 0:
        return None
    depth = 0
    for k in range(j, len(src)):
        if src[k] == "{":
            depth += 1
        elif src[k] == "}":
            depth -= 1
            if depth == 0:
                return src[j:k + 1]
    return None


def count(src, pat):
    return len(re.findall(pat, src))


def css_rules(css, sel):
    """取 selector 列表里**整条**等于 sel 的所有规则体（后代选择器不算）。

    先剥注释再按 `}` 分块：app.css 是「一行多条规则」的紧凑格式，注释块里也写着
    `#gearlist` 与 `overflow:auto`（解释为什么删掉它们），不剥注释就会把注释当选择器。
    """
    clean = re.sub(r"/\*.*?\*/", "", css, flags=re.S)
    out = []
    for m in re.finditer(r"([^{}]+)\{([^{}]*)\}", clean):
        # selector 列表逐项 strip 后再比：分组前面可能带换行/空格，
        # 用 `^` 锚正则会对「\n#routepanel ol」判不中（Batch 4.2c 第一个假失败）。
        sels = {s.strip() for s in m.group(1).split(",")}
        if sel in sels:
            out.append(m.group(2))
    return out


def main():
    # Batch 4.4b: front-end split into 4 in-order scripts; checks read the
    # concatenated load-order view so every assertion stays byte-exact.
    JS_PARTS = ["app-state.js", "app.js", "app-layers.js", "app-extracts.js",
                "app-tasks.js", "app-overlay.js", "app-route.js", "app-mini.js",
                "app-panels.js", "app-tools.js"]
    js = "".join((WEB / f).read_text(encoding="utf-8") for f in JS_PARTS)
    css = (WEB / "app.css").read_text(encoding="utf-8")
    phone = (WEB / "phone.html").read_text(encoding="utf-8")
    index_html = (WEB / "index.html").read_text(encoding="utf-8")
    app_js = (WEB / "app.js").read_text(encoding="utf-8")
    app_state = (WEB / "app-state.js").read_text(encoding="utf-8")

    # 11) 三层脚本加载顺序契约：基础壳层 → 核心主流程 → 独立弹窗，且无 async/defer。
    script_tags = re.findall(r"<script\b([^>]*)>", index_html, flags=re.I)
    script_srcs = []
    for attrs in script_tags:
        m_src = re.search(r'\bsrc\s*=\s*["\']([^"\']+)["\']', attrs, flags=re.I)
        script_srcs.append(m_src.group(1) if m_src else "")
    expected_scripts = ["qr.js", "ui-shell.js", "app-state.js", "app.js", "app-layers.js",
                        "app-extracts.js", "app-tasks.js", "app-overlay.js", "app-route.js",
                        "app-mini.js", "app-panels.js", "app-tools.js", "items-ui.js",
                        "task-tree.js"]
    check("index.html 脚本加载顺序严格符合三层约定",
          script_srcs == expected_scripts, "实际=" + repr(script_srcs))
    check("index.html 脚本均无 async / defer",
          all(not re.search(r"\b(async|defer)\b", attrs, flags=re.I) for attrs in script_tags))
    # 12) 受控状态容器：六分域定义 + app.js 通过 syncTarkovState 同步。
    check("app-state.js 定义 window.TarkovState 六分域",
          bool(re.search(r"window\.TarkovState\s*=", app_state))
          and all(re.search(r"\b" + d + r"\s*:", app_state)
                  for d in ("map", "position", "layers", "tasks", "route", "mini")))
    check("app.js 定义并调用 syncTarkovState",
          bool(re.search(r"function\s+syncTarkovState\s*\(", app_js))
          and count(app_js, r"\bsyncTarkovState\s*\(") >= 2)

    # 1) 一个位置一个圈：三个调用点缺一就会「左边 16 个、图上 7 个」。
    for fn in ("renderDots", "countLayer", "taskShotsOnMap"):
        b = body_of(js, "function " + fn + "(")
        check("app.js " + fn + "() 调用 mergeNearSteps", bool(b) and "mergeNearSteps(" in b)
    # 2) 地名摆位 / 同名折叠 / 居中，各自只有一份。
    check("app.js layoutPlaceLabel 唯一定义", count(js, r"function\s+layoutPlaceLabel\s*\(") == 1)
    check("app.js DUP_PX = 26", bool(re.search(r"\bDUP_PX\s*=\s*26\b", js)))
    check("app.js centerViewOn 唯一定义", count(js, r"function\s+centerViewOn\s*\(") == 1)
    # 3) 攻略卡片的「放手」监听不许挂 pointerdown，且收尾要摘监听。
    rtc = body_of(js, "function revealTaskCard(") or ""
    bad = re.findall(r"addEventListener\s*\(\s*['\"]pointerdown|\.onpointerdown\s*=", rtc)
    check("app.js revealTaskCard 不挂 pointerdown", not bad, "命中 " + str(bad))
    check("app.js revealTaskCard 有关闭清理",
          "stopTaskCardWatch(" in rtc and "removeEventListener" in js)
    # 4) 保存进度必须 ids + done 一起发（只发 ids 会把 done 清成 0）。
    m = re.search(r"fetch\(\s*['\"]tasks-selected['\"]\s*,\s*\{[^}]*method:\s*['\"]POST", js)
    win = js[max(0, m.start() - 700):m.end() + 200] if m else ""
    check("app.js /tasks-selected POST 同时发 ids 与 done",
          bool(m) and bool(re.search(r"\bids\s*:", win)) and bool(re.search(r"\bdone\s*:", win)))
    # 5) 撤离点短名是人工表、不是算法；标签必须带 --inv 反缩放。
    check("app.js EXIT_SHORT_NAMES 存在", bool(re.search(r"const\s+EXIT_SHORT_NAMES\s*=", js)))
    pel = body_of(js, "function placeExitLabel(") or ""
    check("app.js placeExitLabel 保留 scale(var(--inv,1))",
          "scale(var(--inv,1))" in pel, "函数体里没有该变换")
    # 6) 轮询指纹要覆盖故事章节，漏了手机端推进剧情这边永远不重画。
    sig = body_of(js, "function stateSigOf(") or ""
    check("app.js stateSigOf 覆盖 story/storyDone",
          bool(re.search(r"d\.story(?!Done)", sig)) and "d.storyDone" in sig)
    # 7) 亮度滑块拖动期间要挡住 8s 轮询回写。
    check("app.js gamma 拖动保护窗存在",
          "slideHeld" in js and "sliderBusy" in js
          and all(s in js for s in ("'pointerup'", "'pointercancel'", "'change'")))

    # 8) 三个带 --inv 的标记必须同构（少写 scale 会随地图放大变成巨圆）。
    for sel in (".qpin", ".exit", ".kdoor"):
        rules = css_rules(css, sel)
        check("app.css " + sel + " 含 scale(var(--inv,1))",
              any("scale(var(--inv,1))" in r for r in rules), "没有含 scale 的规则")
    # 9) 一个面板只许一个滚动条：这三块都跟着 #side 滚。
    for sel in ("#gearlist", "#routepanel ol", "#scanlostlist"):
        rules = css_rules(css, sel)
        check("app.css " + sel + " 不自己滚",
              bool(rules) and not re.search(r"overflow(-y)?\s*:\s*auto", " ".join(rules)),
              "规则里还有 overflow:auto")
    for sel in ("#routepanel ol", "#scanlostlist"):
        check("app.css " + sel + " 没有 max-height",
              not re.search(r"max-height\s*:", " ".join(css_rules(css, sel))))

    # 10) 返回栈只走页面自己的 __back()，壳层不再碰浏览器历史。
    check("phone.html 暴露 window.__back 与 backLayer",
          "window.__back" in phone and "backLayer" in phone)
    check("phone.html 零 history.back / history.go",
          not re.search(r"history\s*\.\s*(back|go)\s*\(", phone))

    # 13) 统一前端启动入口（DOMContentLoaded 后单次启动）、异常隔离与阵营同步。
    app_layers = (WEB / "app-layers.js").read_text(encoding="utf-8")
    app_route = (WEB / "app-route.js").read_text(encoding="utf-8")
    app_mini = (WEB / "app-mini.js").read_text(encoding="utf-8")
    boot_body = body_of(app_js, "function bootstrapApp(") or ""
    check("app.js 定义 bootstrapApp 并收敛 ResizeObserver / DOMContentLoaded",
          bool(boot_body) and "appBootstrapped" in boot_body
          and "DOMContentLoaded" in app_js
          and "bindMapObservers()" in boot_body
          and "initLayers" in boot_body
          and "initRouteRuntime" in boot_body
          and "bindMiniHost" in boot_body
          and "refresh" in boot_body)
    route_tail = app_route.split("function initRouteRuntime", 1)[0]
    check("app-route.js 不在顶层直接调用 refresh()",
          not re.search(r"(?m)^refresh\s*\(", app_route)
          and "refresh();" not in route_tail)
    check("app-mini.js 不在顶层直接调用 bindMiniHost()",
          not re.search(r"(?m)^bindMiniHost\s*\(", app_mini))
    refresh_body = body_of(app_js, "async function refresh(") or ""
    check("app.js refresh() 隔离网络与渲染异常且不发假断线",
          "fetchT('position'" in refresh_body
          and refresh_body.count("catch (") >= 2
          and "setTimeout(refresh, 750)" in refresh_body)
    init_layers_body = body_of(app_layers, "async function initLayers(") or ""
    check("app-layers.js initLayers() 先预加载后绘制且无空 catch",
          "preloadAllPoiLayers()" in init_layers_body
          and "renderAllLayers()" in init_layers_body
          and init_layers_body.find("preloadAllPoiLayers()") < init_layers_body.find("renderAllLayers()")
          and ".catch(() => {})" not in init_layers_body)
    set_side_body = body_of(app_route, "function setSide(") or ""
    check("app-route.js setSide() 切换阵营立即调用 syncTarkovState()",
          "syncTarkovState()" in set_side_body)

    print("")
    if fails:
        print("FAIL：%d 项不满足" % len(fails))
        return 1
    print("全部 PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
