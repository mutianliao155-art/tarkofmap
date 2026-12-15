#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""前端启动竞态与脚本延迟加载自动化测试（6 组浏览器端到端验收）。

用法：
    python tools/frontend_startup_test.py

零第三方依赖：使用 Python 标准库起本地测试 HTTP 服务，并通过本地 RFC 6455
WebSocket 连接无头 Chrome/Edge DevTools Protocol (CDP) 验证真实浏览器行为：
  1. 主地图正常启动（定位箭头可见、位置持续刷新、7 个楼层按钮及 11 个撤离点标记正常、阵营切换即时同步 TarkovState）
  2. 小地图正常启动（mini.html iframe 内定位箭头可见、位置持续刷新、7 个楼层按钮及 11 个撤离点标记正常）
  3. 延迟加载 app-layers.js（无 is not defined 页面报错、关闭的图层计数不卡在“…”）
  4. 延迟加载 app-extracts.js（无 is not defined 页面报错、关闭的图层计数不卡在“…”）
  5. 延迟加载 app-overlay.js（无虚假“连接中断”提示、/position >= 2 次、spawns.json 已发出）
  6. 延迟加载 app-mini.js（无虚假“连接中断”提示、/position >= 2 次、spawns.json 已发出，并验证渲染异常隔离不阻断轮询）
"""

import base64
import hashlib
import http.server
import json
import os
import re
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
import urllib.request
from pathlib import Path

try:
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")
except Exception:
    pass

ROOT = Path(__file__).resolve().parent.parent
WEB = ROOT / "web"

MIME_TYPES = {
    ".html": "text/html; charset=utf-8",
    ".js": "application/javascript; charset=utf-8",
    ".css": "text/css; charset=utf-8",
    ".json": "application/json; charset=utf-8",
    ".svg": "image/svg+xml",
    ".png": "image/png",
    ".ico": "image/x-icon",
    ".webmanifest": "application/manifest+json; charset=utf-8",
}

DEFAULT_LAYERS = {
    "extracts": True,
    "transits": True,
    "doors": True,
    "quests": True,
    "track": True,
    "loot": False,
    "caches": True,
    "switches": False,
    "weapons": False,
    "spawns": False,
    "yxpoi": True,
    "tasksteps": True,
    "showdonepoi": False,
    "yx_label": True,
    "yx_mark": True,
    "yx_key": True,
    "yx_doc": True,
    "yx_boss": True,
    "yx_side": True,
    "yx_misc": True,
}


class MinimalCDPWebSocket:
    """最小化 RFC 6455 客户端，仅用于连接本机 127.0.0.1 的 CDP WebSocket。"""

    def __init__(self, ws_url, timeout=10.0):
        parsed = urllib.parse.urlparse(ws_url)
        host = parsed.hostname or "127.0.0.1"
        port = parsed.port or 80
        path = parsed.path or "/"
        if parsed.query:
            path += "?" + parsed.query
        self.sock = socket.create_connection((host, port), timeout=timeout)
        self.sock.settimeout(timeout)
        key = base64.b64encode(os.urandom(16)).decode("ascii")
        req = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {host}:{port}\r\n"
            "Upgrade: websocket\r\n"
            "Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            "Sec-WebSocket-Version: 13\r\n\r\n"
        )
        self.sock.sendall(req.encode("ascii"))
        buf = b""
        while b"\r\n\r\n" not in buf:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise RuntimeError("WebSocket handshake EOF")
            buf += chunk
        header, rest = buf.split(b"\r\n\r\n", 1)
        if b"101 " not in header.splitlines()[0]:
            raise RuntimeError(f"WebSocket handshake failed: {header!r}")
        expected_accept = base64.b64encode(
            hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode("ascii")).digest()
        ).decode("ascii")
        if expected_accept.encode("ascii") not in header:
            raise RuntimeError("WebSocket Sec-WebSocket-Accept mismatch")
        self._buf = bytearray(rest)
        self._lock = threading.Lock()
        self._msg_id = 0
        self._pending = {}
        self._events = []
        self._closed = False
        self._reader = threading.Thread(target=self._read_loop, daemon=True)
        self._reader.start()

    def _recv_exact(self, n):
        while len(self._buf) < n:
            chunk = self.sock.recv(65536)
            if not chunk:
                raise EOFError("WebSocket closed")
            self._buf.extend(chunk)
        out = bytes(self._buf[:n])
        del self._buf[:n]
        return out

    def _recv_frame(self):
        b1, b2 = self._recv_exact(2)
        fin = (b1 & 0x80) != 0
        opcode = b1 & 0x0F
        masked = (b2 & 0x80) != 0
        length = b2 & 0x7F
        if length == 126:
            length = struct.unpack("!H", self._recv_exact(2))[0]
        elif length == 127:
            length = struct.unpack("!Q", self._recv_exact(8))[0]
        mask_key = self._recv_exact(4) if masked else b""
        payload = self._recv_exact(length)
        if masked:
            payload = bytes(payload[i] ^ mask_key[i % 4] for i in range(length))
        return fin, opcode, payload

    def _send_frame(self, opcode, payload_bytes):
        mask_key = os.urandom(4)
        length = len(payload_bytes)
        header = bytearray([0x80 | opcode])
        if length < 126:
            header.append(0x80 | length)
        elif length < 65536:
            header.append(0x80 | 126)
            header.extend(struct.pack("!H", length))
        else:
            header.append(0x80 | 127)
            header.extend(struct.pack("!Q", length))
        header.extend(mask_key)
        masked = bytes(payload_bytes[i] ^ mask_key[i % 4] for i in range(length))
        with self._lock:
            self.sock.sendall(bytes(header) + masked)

    def _read_loop(self):
        frag = bytearray()
        try:
            while not self._closed:
                fin, opcode, payload = self._recv_frame()
                if opcode == 0x8:  # close
                    break
                if opcode == 0x9:  # ping -> pong
                    self._send_frame(0xA, payload)
                    continue
                if opcode == 0xA:  # pong
                    continue
                if opcode in (0x1, 0x2, 0x0):
                    frag.extend(payload)
                    if fin:
                        data = json.loads(frag.decode("utf-8", errors="replace"))
                        frag.clear()
                        if "id" in data:
                            ev = self._pending.get(data["id"])
                            if ev:
                                ev["result"] = data
                                ev["event"].set()
                        else:
                            self._events.append(data)
        except Exception:
            pass
        finally:
            self._closed = True
            for ev in list(self._pending.values()):
                ev["event"].set()

    def call(self, method, params=None, timeout=15.0):
        with self._lock:
            self._msg_id += 1
            cid = self._msg_id
        ev = {"event": threading.Event(), "result": None}
        self._pending[cid] = ev
        msg = json.dumps({"id": cid, "method": method, "params": params or {}})
        self._send_frame(0x1, msg.encode("utf-8"))
        if not ev["event"].wait(timeout):
            self._pending.pop(cid, None)
            raise TimeoutError(f"CDP call {method} timed out")
        self._pending.pop(cid, None)
        res = ev["result"]
        if not res:
            raise RuntimeError(f"CDP connection closed during {method}")
        if "error" in res:
            raise RuntimeError(f"CDP error in {method}: {res['error']}")
        return res.get("result", {})

    def evaluate(self, expression, await_promise=False):
        res = self.call(
            "Runtime.evaluate",
            {
                "expression": expression,
                "returnByValue": True,
                "awaitPromise": await_promise,
            },
        )
        if "exceptionDetails" in res:
            raise RuntimeError(f"JS exception during eval: {res['exceptionDetails']}")
        return res.get("result", {}).get("value")

    def pop_events(self):
        out = self._events[:]
        self._events.clear()
        return out

    def close(self):
        self._closed = True
        try:
            self._send_frame(0x8, b"")
        except Exception:
            pass
        try:
            self.sock.close()
        except Exception:
            pass


class TestServerState:
    def __init__(self, delays=None):
        self.delays = delays or {}
        self.lock = threading.Lock()
        self.position_hits = 0
        self.requests = []
        self.maps_data = json.loads((ROOT / "maps.json").read_text(encoding="utf-8"))
        self.reserve_map = self.maps_data["rezervbase"]
        self.route_data = None
        self.route_want = False

    def record(self, path):
        with self.lock:
            self.requests.append(path)

    def next_position(self):
        with self.lock:
            self.position_hits += 1
            step = self.position_hits
        now_ms = int(time.time() * 1000)
        return {
            "Position": {
                "U": 0.45 + 0.004 * (step % 15),
                "V": 0.48 + 0.003 * (step % 15),
                "X": 10.0 + step * 2.0,
                "Y": 1.2,
                "Z": 25.0 + step * 1.5,
                "Angle": (30 + step * 10) % 360,
                "Name": f"2026-12-15_shot_{step}.png",
            },
            "Map": self.reserve_map,
            "ID": "rezervbase",
            "Error": "",
            "Folder": "C:\\MockShots",
            "Logs": "C:\\MockLogs",
            "LogError": "",
            "Manual": "",
            "Floor": self.reserve_map.get("Image", ""),
            "FloorKey": "maps/Reserve.svg#key=1",
            "ManualFloor": "",
            "Floors": self.reserve_map.get("Floors", []),
            "Raid": "mock-raid-001",
            "Previous": False,
            "Side": "pmc",
            "Phase": "raid",
            "Session": "Pve",
            "RaidStarted": now_ms - 60000,
            "RaidEnded": 0,
            "ShotAt": now_ms,
        }


class SilentThreadingHTTPServer(http.server.ThreadingHTTPServer):
    daemon_threads = True

    def handle_error(self, request, client_address):
        _, exc, _ = sys.exc_info()
        if isinstance(exc, (ConnectionAbortedError, ConnectionResetError, BrokenPipeError)):
            return
        super().handle_error(request, client_address)


def make_handler(state: TestServerState):
    class Handler(http.server.BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, format, *args):
            pass

        def _send(self, code, body_bytes, content_type):
            try:
                self.send_response(code)
                self.send_header("Content-Type", content_type)
                self.send_header("Content-Length", str(len(body_bytes)))
                self.send_header("Cache-Control", "no-store")
                self.end_headers()
                self.wfile.write(body_bytes)
            except (ConnectionAbortedError, ConnectionResetError, BrokenPipeError):
                pass

        def _send_json(self, obj, code=200):
            self._send(code, json.dumps(obj, ensure_ascii=False).encode("utf-8"), "application/json; charset=utf-8")

        def do_GET(self):
            parsed = urllib.parse.urlparse(self.path)
            path = parsed.path
            state.record(path)
            delay = state.delays.get(path, 0)
            if delay > 0:
                time.sleep(delay)

            if path == "/":
                path = "/index.html"
            elif path == "/mini":
                path = "/mini.html"

            if path == "/position":
                self._send_json(state.next_position())
                return
            if path == "/layers":
                self._send_json(DEFAULT_LAYERS)
                return
            if path == "/app-version":
                self._send_json({"name": "塔科夫本地地图", "version": "1.3.16", "line": "v1.3.16-test"})
                return
            if path == "/tasks-selected":
                self._send_json({"ids": [], "done": [], "story": [], "storyDone": [], "version": 1})
                return
            if path == "/quest-events":
                self._send_json({"changed": False, "added": [], "failed": [], "accepted": [], "unlocks": []})
                return
            if path == "/task-guides.json":
                self._send_json({})
                return
            if path == "/autoshot":
                self._send_json({"enabled": False, "seconds": 10, "follow": True})
                return
            if path == "/shotclean":
                self._send_json({"enabled": False, "keep": 200, "total": 0, "auto": 0})
                return
            if path == "/gamma":
                self._send_json({"applied": False, "monitors": 1, "preset": "default", "presets": [], "params": {"gamma": 1, "brightness": 0, "contrast": 1, "temperature": 0}})
                return
            if path == "/hotkeys":
                self._send_json({"enabled": False, "actions": [], "conflicts": []})
                return
            if path == "/update-status":
                self._send_json({"running": False, "done": False})
                return
            if path == "/topmost":
                self._send_json({"on": False})
                return
            if path == "/mobile-links":
                self._send_json({"Enabled": False, "URLs": []})
                return
            if path == "/route":
                self._send_json(state.route_data)
                return
            if path == "/route-want":
                self._send_json({"want": state.route_want})
                return
            if path == "/mini/state":
                self._send_json({"opacity": 0.92, "clickThrough": True})
                return

            rel = path.lstrip("/")
            for base in (WEB, ROOT):
                candidate = (base / rel).resolve()
                if str(candidate).startswith(str(base.resolve())) and candidate.is_file():
                    ctype = MIME_TYPES.get(candidate.suffix.lower(), "application/octet-stream")
                    self._send(200, candidate.read_bytes(), ctype)
                    return

            self._send(404, b"not found", "text/plain; charset=utf-8")

        def do_POST(self):
            parsed = urllib.parse.urlparse(self.path)
            path = parsed.path
            state.record(path)
            length = int(self.headers.get("Content-Length", "0") or "0")
            body = self.rfile.read(length) if length > 0 else b""
            if path == "/route":
                try:
                    state.route_data = json.loads(body.decode("utf-8")) if body else None
                except Exception:
                    state.route_data = None
                self.send_response(204)
                self.end_headers()
                return
            if path == "/route-want":
                qs = urllib.parse.parse_qs(parsed.query)
                state.route_want = qs.get("on", ["1"])[0] != "0"
                self._send_json({"want": state.route_want})
                return
            self._send_json({"ok": True})

    return Handler


def find_browser():
    env_bin = os.environ.get("CHROME_BIN") or os.environ.get("BROWSER_BIN")
    candidates = [
        env_bin,
        r"C:\Program Files\Google\Chrome\Application\chrome.exe",
        r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe",
        r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
        r"C:\Program Files\Microsoft\Edge\Application\msedge.exe",
        shutil.which("chrome"),
        shutil.which("msedge"),
        shutil.which("google-chrome"),
    ]
    for c in candidates:
        if c and Path(c).is_file():
            return str(c)
    raise RuntimeError("未找到 Chrome 或 Edge 可执行文件，无法执行浏览器自动化测试")


def free_port():
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def cdp_json(port, endpoint):
    with urllib.request.urlopen(f"http://127.0.0.1:{port}{endpoint}", timeout=5) as resp:
        return json.loads(resp.read().decode("utf-8"))


class BrowserRunner:
    def __init__(self, browser_bin):
        self.browser_bin = browser_bin
        self.cdp_port = free_port()
        self.user_dir = tempfile.mkdtemp(prefix="tarkov-cdp-")
        args = [
            browser_bin,
            "--headless=new",
            f"--remote-debugging-port={self.cdp_port}",
            f"--user-data-dir={self.user_dir}",
            "--no-first-run",
            "--no-default-browser-check",
            "--disable-gpu",
            "--disable-background-timer-throttling",
            "--disable-backgrounding-occluded-windows",
            "--window-size=1440,900",
            "about:blank",
        ]
        self.proc = subprocess.Popen(args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        deadline = time.time() + 15.0
        while time.time() < deadline:
            try:
                cdp_json(self.cdp_port, "/json/version")
                return
            except Exception:
                time.sleep(0.15)
        self.close()
        raise RuntimeError("Headless 浏览器启动超时")

    def new_tab(self, url="about:blank"):
        req = urllib.request.Request(
            f"http://127.0.0.1:{self.cdp_port}/json/new?{urllib.parse.quote(url, safe='')}",
            method="PUT",
        )
        with urllib.request.urlopen(req, timeout=5) as resp:
            info = json.loads(resp.read().decode("utf-8"))
        ws = MinimalCDPWebSocket(info["webSocketDebuggerUrl"], timeout=15.0)
        ws.call("Runtime.enable")
        ws.call("Page.enable")
        return info["id"], ws

    def close_tab(self, target_id, ws):
        if ws:
            ws.close()
        try:
            urllib.request.urlopen(f"http://127.0.0.1:{self.cdp_port}/json/close/{target_id}", timeout=3).read()
        except Exception:
            pass

    def targets(self):
        return cdp_json(self.cdp_port, "/json/list")

    def close(self):
        try:
            self.proc.terminate()
            self.proc.wait(timeout=5)
        except Exception:
            try:
                self.proc.kill()
            except Exception:
                pass
        shutil.rmtree(self.user_dir, ignore_errors=True)


def collect_errors(ws, errors_out, console_errors_out):
    for ev in ws.pop_events():
        method = ev.get("method")
        params = ev.get("params", {})
        if method == "Runtime.exceptionThrown":
            det = params.get("exceptionDetails", {})
            ex = det.get("exception", {})
            msg = ex.get("description") or ex.get("value") or det.get("text") or str(det)
            errors_out.append(msg)
        elif method == "Runtime.consoleAPICalled" and params.get("type") == "error":
            args = [str(a.get("value") if "value" in a else a.get("description", "")) for a in params.get("args", [])]
            console_errors_out.append(" ".join(args))


def wait_until(cond_fn, timeout=8.0, interval=0.1, label="condition"):
    deadline = time.time() + timeout
    last_val = None
    while time.time() < deadline:
        last_val = cond_fn()
        if last_val:
            return last_val
        time.sleep(interval)
    raise AssertionError(f"等待 {label} 超时（最后状态={last_val!r}）")


def start_mock_server(delays=None):
    state = TestServerState(delays=delays)
    srv = SilentThreadingHTTPServer(("127.0.0.1", 0), make_handler(state))
    port = srv.server_address[1]
    t = threading.Thread(target=srv.serve_forever, daemon=True)
    t.start()
    return srv, state, port


def inspect_map_dom(ws):
    return ws.evaluate(
        """(() => {
          const marker = document.querySelector('#marker');
          const mr = marker ? marker.getBoundingClientRect() : null;
          const markerVisible = !!(marker && !marker.hidden && mr && mr.width > 0 && mr.height > 0);
          const floors = document.querySelectorAll('#floorbar button').length;
          const exits = document.querySelectorAll('#extracts .exit').length;
          const status = (document.querySelector('#status') || {}).textContent || '';
          const detail = (document.querySelector('#detail') || {}).textContent || '';
          const counts = {};
          for (const el of document.querySelectorAll('#layerbox .cnt')) {
            counts[el.dataset.count] = el.textContent.trim();
          }
          const stateSide = (window.TarkovState && window.TarkovState.map && window.TarkovState.map.raidSide) || '';
          return {
            readyState: document.readyState,
            markerVisible,
            markerLeft: marker ? marker.style.left : '',
            markerTop: marker ? marker.style.top : '',
            floors,
            exits,
            status,
            detail,
            counts,
            stateSide,
          };
        })()"""
    )


def assert_no_page_errors(page_errors, label):
    if page_errors:
        raise AssertionError(f"[{label}] 出现未捕获页面报错：{page_errors}")
    for err in page_errors:
        if "is not defined" in err:
            raise AssertionError(f"[{label}] 出现 is not defined 报错：{err}")


def run_single_map_case(browser: BrowserRunner, name: str, delays=None, check_closed_counts=False, check_spawns_req=False, check_side_sync=False, check_render_error_isolation=False):
    srv, state, port = start_mock_server(delays=delays)
    tid = None
    ws = None
    page_errors = []
    console_errors = []
    try:
        tid, ws = browser.new_tab(f"http://127.0.0.1:{port}/index.html")

        def ready_check():
            collect_errors(ws, page_errors, console_errors)
            if page_errors:
                return True
            with state.lock:
                hits = state.position_hits
            if hits < 2:
                return False
            d = inspect_map_dom(ws)
            if not d["markerVisible"] or d["floors"] != 7 or d["exits"] != 11:
                return False
            if check_closed_counts:
                for k in ("spawns", "loot", "switches", "weapons"):
                    if not re.fullmatch(r"\d+", d["counts"].get(k, "")):
                        return False
            return d

        dom = wait_until(ready_check, timeout=10.0, label=name)
        collect_errors(ws, page_errors, console_errors)
        assert_no_page_errors(page_errors, name)
        if console_errors:
            raise AssertionError(f"[{name}] 出现 console.error：{console_errors}")
        if "连接中断" in dom["status"]:
            raise AssertionError(f"[{name}] 出现虚假“连接中断”提示：{dom['status']}")
        if not dom["markerVisible"]:
            raise AssertionError(f"[{name}] 定位箭头不可见")
        if dom["floors"] != 7:
            raise AssertionError(f"[{name}] 楼层按钮数量应为 7，实际 {dom['floors']}")
        if dom["exits"] != 11:
            raise AssertionError(f"[{name}] 撤离点标记数量应为 11，实际 {dom['exits']}")

        # 验证位置持续刷新（等待 position_hits 再增且 detail 改变）
        first_detail = dom["detail"]
        wait_until(
            lambda: (
                collect_errors(ws, page_errors, console_errors)
                or (inspect_map_dom(ws)["detail"] != first_detail and state.position_hits >= 3)
            ),
            timeout=5.0,
            label=f"{name} 位置持续刷新",
        )
        assert_no_page_errors(page_errors, name)

        if check_closed_counts:
            dom2 = inspect_map_dom(ws)
            for k in ("spawns", "loot", "switches", "weapons"):
                val = dom2["counts"].get(k, "")
                if val == "…" or not re.fullmatch(r"\d+", val):
                    raise AssertionError(f"[{name}] 关闭图层 {k} 计数异常（卡在“…”或非数字）：{val!r}")

        if check_spawns_req:
            with state.lock:
                reqs = list(state.requests)
            if "/spawns.json" not in reqs:
                raise AssertionError(f"[{name}] 未发出 /spawns.json 请求，实际请求：{reqs}")

        if check_side_sync:
            res = ws.evaluate(
                """(() => {
                  const scavBtn = document.querySelector('#sideswitch button[data-side="scav"]');
                  const pmcBtn = document.querySelector('#sideswitch button[data-side="pmc"]');
                  scavBtn.click();
                  const afterScav = window.TarkovState.map.raidSide;
                  pmcBtn.click();
                  const afterPmc = window.TarkovState.map.raidSide;
                  return { afterScav, afterPmc };
                })()"""
            )
            if res["afterScav"] != "scav" or res["afterPmc"] != "pmc":
                raise AssertionError(f"[{name}] 阵营切换未立即同步 TarkovState：{res}")

        if check_render_error_isolation:
            before_hits = state.position_hits
            ws.evaluate(
                """(() => {
                  const orig = window.miniFollowTick;
                  let thrown = false;
                  window.miniFollowTick = function () {
                    if (!thrown) {
                      thrown = true;
                      throw new Error('injected render boom');
                    }
                    return orig.apply(this, arguments);
                  };
                })()"""
            )
            wait_until(
                lambda: state.position_hits >= before_hits + 2,
                timeout=5.0,
                label=f"{name} 渲染抛错后轮询恢复",
            )
            collect_errors(ws, page_errors, console_errors)
            assert_no_page_errors(page_errors, f"{name}-隔离")
            if not any("injected render boom" in c for c in console_errors):
                raise AssertionError(f"[{name}] 渲染抛错后未记录错误日志：{console_errors}")
            dom_after = inspect_map_dom(ws)
            if "连接中断" in dom_after["status"]:
                raise AssertionError(f"[{name}] 渲染抛错触发了虚假“连接中断”：{dom_after['status']}")
            if not dom_after["markerVisible"]:
                raise AssertionError(f"[{name}] 渲染抛错后定位箭头消失")

        print(f"[PASS] {name}")
    finally:
        browser.close_tab(tid, ws)
        srv.shutdown()
        srv.server_close()


def inspect_mini_dom(ws):
    return ws.evaluate(
        """(() => {
          const frame = document.querySelector('#frame');
          const doc = frame && frame.contentDocument;
          const win = frame && frame.contentWindow;
          if (!doc || !win) return null;
          const marker = doc.querySelector('#marker');
          const mr = marker ? marker.getBoundingClientRect() : null;
          const markerVisible = !!(marker && !marker.hidden && mr && mr.width > 0 && mr.height > 0);
          const floors = doc.querySelectorAll('#floorbar button').length;
          const exits = doc.querySelectorAll('#extracts .exit').length;
          const status = (doc.querySelector('#status') || {}).textContent || '';
          const detail = (doc.querySelector('#detail') || {}).textContent || '';
          const hintHidden = !!(document.querySelector('#hint') && document.querySelector('#hint').hidden);
          const title = (document.querySelector('#titleName') || {}).textContent || '';
          return {
            readyState: doc.readyState,
            markerVisible,
            floors,
            exits,
            status,
            detail,
            hintHidden,
            title,
            miniDbg: typeof win.__miniDbg === 'function' ? win.__miniDbg() : null,
          };
        })()"""
    )


def run_mini_map_case(browser: BrowserRunner):
    name = "测试 2：小地图正常启动"
    srv, state, port = start_mock_server()
    tid = None
    ws = None
    page_errors = []
    console_errors = []
    try:
        tid, ws = browser.new_tab(f"http://127.0.0.1:{port}/mini")

        def ready_check():
            collect_errors(ws, page_errors, console_errors)
            if page_errors:
                return True
            with state.lock:
                hits = state.position_hits
            if hits < 2:
                return False
            d = inspect_mini_dom(ws)
            if not d or not d["markerVisible"] or d["floors"] != 7 or d["exits"] != 11 or not d["hintHidden"]:
                return False
            return d

        dom = wait_until(ready_check, timeout=10.0, label=name)
        collect_errors(ws, page_errors, console_errors)
        assert_no_page_errors(page_errors, name)
        if console_errors:
            raise AssertionError(f"[{name}] 出现 console.error：{console_errors}")
        if "连接中断" in dom["status"]:
            raise AssertionError(f"[{name}] 出现虚假“连接中断”提示：{dom['status']}")
        if "储备站" not in dom["title"]:
            raise AssertionError(f"[{name}] 外壳标题未显示储备站：{dom['title']!r}")
        if not dom["miniDbg"]:
            raise AssertionError(f"[{name}] 小地图 iframe 内未挂载 __miniDbg")

        first_detail = dom["detail"]
        wait_until(
            lambda: (
                collect_errors(ws, page_errors, console_errors)
                or ((d2 := inspect_mini_dom(ws)) and d2["detail"] != first_detail and state.position_hits >= 3)
            ),
            timeout=5.0,
            label=f"{name} 位置持续刷新",
        )
        assert_no_page_errors(page_errors, name)
        print(f"[PASS] {name}")
    finally:
        browser.close_tab(tid, ws)
        srv.shutdown()
        srv.server_close()


def main():
    browser_bin = find_browser()
    print(f"使用浏览器: {browser_bin}")
    browser = BrowserRunner(browser_bin)
    try:
        run_single_map_case(
            browser,
            "测试 1：主地图正常启动（含阵营同步）",
            check_closed_counts=True,
            check_spawns_req=True,
            check_side_sync=True,
        )
        run_mini_map_case(browser)
        run_single_map_case(
            browser,
            "测试 3：延迟加载 app-layers.js",
            delays={"/app-layers.js": 0.65},
            check_closed_counts=True,
            check_spawns_req=True,
        )
        run_single_map_case(
            browser,
            "测试 4：延迟加载 app-extracts.js",
            delays={"/app-extracts.js": 0.65},
            check_closed_counts=True,
            check_spawns_req=True,
        )
        run_single_map_case(
            browser,
            "测试 5：延迟加载 app-overlay.js",
            delays={"/app-overlay.js": 0.65},
            check_closed_counts=True,
            check_spawns_req=True,
        )
        run_single_map_case(
            browser,
            "测试 6：延迟加载 app-mini.js（含渲染异常隔离）",
            delays={"/app-mini.js": 0.65},
            check_closed_counts=True,
            check_spawns_req=True,
            check_render_error_isolation=True,
        )
    finally:
        browser.close()
    print("\n全部 6 组浏览器启动与延迟加载测试 PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
