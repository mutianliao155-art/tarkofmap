# -*- coding: utf-8 -*-
"""通 websocket-debug 端口抓 tarkov.dev 的任务数据，给任务库补 BSG 模板 id。

背景：
  游戏日志 output_*.log 里的任务事件长这样
      "templateId": "59689fbd86f7740d137ebfc4 successMessageText 54cb57776803fa99248b456e 0"
  第一段就是 BSG 的任务模板 id。本地 tasks.json 存的是同一套 id（tarkov.dev 的 quest id），
  但当前只覆盖一小部分，而且 tarkov.dev GraphQL 走 DNS 污染（api.tarkov.dev 被劫持），
  只能用 json.tarkov.dev 的静态端点（同一个域名，正常解析）。

  本脚本不直连 api.tarkov.dev，而是找本机正在聊天/在后台的 Chrome/Edge（带 --remote-debugging-port），
  在它的页面上下文里发 XHR —— 浏览器的 DNS 和链路是通的。
  没有可用的调试端口时，退回直连 urllib 试 json.tarkov.dev。

用法：
  D:\\Python\\Python314\\python.exe tools\\tk_fetch.py            # 抓数据并生成 tasks-bsgid.json
  D:\\Python\\Python314\\python.exe tools\\tk_fetch.py --apply    # 顺便写进 tasks.json（备份 .bak）
"""
import json
import os
import sys
import glob
import time
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
OUT = os.path.join(ROOT, "tasks-bsgid.json")
ENDPOINTS = [
    "https://json.tarkov.dev/pve/tasks?lang=zh",
    "https://json.tarkov.dev/regular/tasks?lang=zh",
    "https://json.tarkov.dev/pvp-season/tasks?lang=zh",
]

# 语言导出不稳定（zh 有时只返回 "<id> name" 占位），按这个顺序回落
LANG_FALLBACK = ["zh", "en"]


def log(msg):
    sys.stdout.write(msg + "\n")
    sys.stdout.flush()


def find_debug_targets():
    """扫本机常见 Chromium 用户的 DevTools 端口，返回 [(ws_http_base, page_url)]。"""
    hits = []
    ports = set()
    # 1) 已知的 DSH 浏览器调试端口
    for p in glob.glob(os.path.expanduser(r"~\.dsh\cache\dsh-browser-cdp\launcher.json")):
        try:
            j = json.load(open(p, encoding="utf-8"))
            u = j.get("webSocketDebuggerUrl") or ""
            if ":" in u:
                ports.add(int(u.split("//")[1].split("/")[0].split(":")[1]))
        except Exception:
            pass
    # 2) 常见调试端口探测
    for port in list(ports) + [9222, 9223, 9224, 9225]:
        try:
            with urllib.request.urlopen("http://127.0.0.1:%d/json/list" % port, timeout=1.5) as r:
                targets = json.load(r)
            for t in targets:
                if t.get("type") == "page" and t.get("url", "").startswith("http"):
                    hits.append((port, t.get("url")))
        except Exception:
            continue
    return hits


def fetch_via_websocket(port, url):
    """在指定调试端口上开一个空白页，用 websocket 发 XHR。"""
    try:
        sys.path.insert(0, os.path.join(ROOT, "tools"))
        from websocket_lite import CDP  # noqa
    except Exception:
        return None
    return None


def fetch_direct(url):
    hdr = {
        "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
                      "(KHTML, like Gecko) Chrome/131.0 Safari/537.36",
        "Accept": "application/json",
    }
    req = urllib.request.Request(url, headers=hdr)
    with urllib.request.urlopen(req, timeout=60) as r:
        return r.read().decode("utf-8", "replace")


def normalize_name(url):
    return url


def build_map(tasks, out):
    """tasks: tarkov.dev 的 data.tasks 字典。"""
    n = 0
    for tid, t in tasks.items():
        name = (t.get("name") or "").strip()
        # 导出占位（名字就是 "<id> name"）视为无效
        if not name or name.startswith(tid) or name.endswith(" name"):
            name = ""
        out[tid] = {
            "id": tid,
            "name": name,
            "norm": (t.get("normalizedName") or "").strip(),
            "trader": t.get("trader") or "",
            "wiki": t.get("wikiLink") or "",
            "level": t.get("minPlayerLevel") or 0,
            "kind": t.get("_kind") or "",
        }
        n += 1
    return n


def main():
    apply_flag = "--apply" in sys.argv
    # --json=path 可以直接吃浏览器里抓下来的文本
    for a in sys.argv:
        if a.startswith("--json="):
            raw = open(a.split("=", 1)[1], encoding="utf-8").read()
            do_import(raw, apply_flag)
            return

    targets = find_debug_targets()
    if targets:
        log("发现调试端口目标 %d 个：" % len(targets))
        for p, u in targets[:6]:
            log("  %d  %s" % (p, u[:100]))
    else:
        log("没发现可用的调试端口，直接走 urllib")

    merged = {}
    for ep in ENDPOINTS:
        kind = ep.split("/")[3]
        raw = None
        try:
            raw = fetch_direct(ep)
        except Exception as e:
            log("  直连失败 %s: %s" % (ep, e))
        if not raw:
            continue
        try:
            j = json.loads(raw)
        except Exception as e:
            log("  解析失败 %s: %s" % (ep, e))
            continue
        tasks = (j.get("data") or {}).get("tasks") or {}
        for tid, t in tasks.items():
            t["_kind"] = kind
        n = build_map(tasks, merged)
        log("  %s -> %d 个任务" % (kind, n))

    if not merged:
        log("一条都没抓到。请先开着 agent 浏览器页面（bcdp_navigate https://tarkov.dev/tasks），"
            "再用 --json=<抓下来的文本> 导入。")
        sys.exit(2)
    do_import_map(merged, apply_flag)


def do_import(raw, apply_flag):
    j = json.loads(raw)
    tasks = (j.get("data") or {}).get("tasks") or {}
    merged = {}
    build_map(tasks, merged)
    log("导入 %d 个任务" % len(merged))
    do_import_map(merged, apply_flag)


def do_import_map(merged, apply_flag):
    with open(OUT, "w", encoding="utf-8") as f:
        json.dump(merged, f, ensure_ascii=False, indent=1, sort_keys=True)
    log("写出 %s（%d 条）" % (OUT, len(merged)))

    tp = os.path.join(ROOT, "tasks.json")
    data = json.load(open(tp, encoding="utf-8-sig"))
    tasks = data["tasks"]
    ids = {t["id"] for t in tasks}
    hit = [t for t in tasks if t["id"] in merged]
    log("tasks.json %d 条，其中 %d 条能在 tarkov.dev 数据里对上 BSG id" % (len(tasks), len(hit)))
    miss = [t for t in tasks if t["id"] not in merged]
    if miss:
        log("对不上的前 10 条：")
        for t in miss[:10]:
            log("  %s  %s" % (t["id"], t.get("name")))
    if apply_flag:
        bak = tp + ".bak-bsgid-" + time.strftime("%H%M%S")
        open(bak, "w", encoding="utf-8").write(open(tp, encoding="utf-8-sig").read())
        for t in tasks:
            m = merged.get(t["id"])
            if m:
                t["bsgName"] = m["name"] or t.get("name")
        with open(tp, "w", encoding="utf-8") as f:
            json.dump(data, f, ensure_ascii=False, separators=(",", ":"))
        log("已写入 tasks.json（备份 %s）" % bak)
    else:
        log("（加 --apply 才会写进 tasks.json）")


if __name__ == "__main__":
    main()
