# -*- coding: utf-8 -*-
"""生成导航语音包：用本机大肥鱼音色（IndexTTS，127.0.0.1:8138）离线合成，产物放 voice/。

为什么要离线预合成而不是运行时调用：
- 大肥鱼的语音服务在「游戏模式 / 采集时」会被 voice_service.py 主动停掉让显存，
  打塔科夫的时候它常常不在；而且真调用一次要 2~6 秒，播报等不起。
- 预合成好的片段是纯本地 wav，WebView2 直接播，不依赖任何后端、不吃 GPU。

片段的命名和语义见 CLIPS；运行时由 app.js 拼接播放（方向 + 数字 + 米 + 转弯 等）。
重跑本脚本 = 重新生成整包（幂等，同名覆盖）。

用法:
  D:\\Python\\Python314\\python.exe tools\\gen_voice_pack.py            # 全量
  D:\\Python\\Python314\\python.exe tools\\gen_voice_pack.py --only d-left,a-left
  D:\\Python\\Python314\\python.exe tools\\gen_voice_pack.py --only p-front-30
"""
import array
import io
import json
import os
import sys
import threading
import time
import urllib.request
import wave

TTS = "http://127.0.0.1:8138/tts"
HEALTH = "http://127.0.0.1:8138/health"
# 大肥鱼的音色参考：active_voice.txt 指向的那个（改名了也能跑，下面会自动读）
VOICE_DIR = r"D:\dafeiyu\indextts-voice\voices"
ACTIVE_TXT = r"D:\dafeiyu\indextts-voice\active_voice.txt"
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT = os.path.join(ROOT, "voice")
WORKERS = 3          # 并发合成；服务是单卡，3 路实测不排队太久
TRIM_DB = 0.012      # 旧门限，仅保留兼容
VOICE_DB = 0.50      # 判定「人声起点」的相对门限：句首气声峰值实测 ~0.43 满幅，元音远高于它
BREATH_DB = 0.10     # 低于这个比例的清零；气声主体在 0.05~0.43 之间，要连它一起抹掉
RESTART_MS = 14      # 起点前若存在这么长的静音，就从它后面重起（去掉句首那口气）
LEAD_SCAN_MS = 450   # 只在起点后这么长范围内找「气声—静音—真起音」的结构
PAD_MS = 55          # 首尾各留一点余量，别把气口削掉
FADE_MS = 8
PAD_MS = 55          # 首尾各留一点余量，别把气口削掉
FADE_MS = 8
NOISE_MIN_MS = 90    # 比这更短的「不响」间隙算句中气口，不切（切了会断句）
ONSET_BLK_MS = 20.0   # 句首扫描的块长
ONSET_LEAD_MS = 1200  # 只在前 1.2 秒找起点（再长就不是气声了）
ONSET_SIL_RATIO = 0.40  # 候选块前面那块峰值低于全段峰的 40% 就算「不响」，直接丢



def _write_seg(seg, rate, dst):
    with wave.open(dst, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(rate)
        w.writeframes(seg.tobytes())


def active_ref():
    try:
        p = open(ACTIVE_TXT, encoding="utf-8").read().strip()
        if p and os.path.exists(p):
            return p
    except Exception:
        pass
    for name in ("auto_live_20261123.wav", "ref_dafeiyu.wav"):
        p = os.path.join(VOICE_DIR, name)
        if os.path.exists(p):
            return p
    raise SystemExit("找不到大肥鱼音色参考 wav：%s" % VOICE_DIR)


def num_cn(n):
    """1~99 的中文读法（合成时用汉字，避免 TTS 把数字读成英文）。"""
    d = "零一二三四五六七八九"
    if n < 10:
        return d[n]
    if n < 20:
        return "十" + ("" if n == 10 else d[n % 10])
    return d[n // 10] + "十" + ("" if n % 10 == 0 else d[n % 10])


# 整句分段用到的方向词与距离档
DIRS = {
    "front": "正前方", "frontleft": "左前方", "left": "左边", "backleft": "左后方",
    "back": "身后", "backright": "右后方", "right": "右边", "frontright": "右前方",
}
SEG_METERS = [1, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 60, 70, 80, 90, 100, 150, 200, 300]


def meter_cn(m):
    """距离的中文读法（整句用；1 米要加量词）。"""
    if m == 1:
        return "一"
    if m < 100:
        return num_cn(m)
    if m == 100:
        return "一百"
    if m == 150:
        return "一百五"
    if m == 200:
        return "二百"
    if m == 300:
        return "三百"
    return num_cn(m // 100) + "百"


def build_clips():
    c = {}
    # —— 相对方向（跟当前朝向比）——
    c["d-front"] = "正前方"
    c["d-frontleft"] = "左前方"
    c["d-left"] = "左边"
    c["d-backleft"] = "左后方"
    c["d-back"] = "身后"
    c["d-backright"] = "右后方"
    c["d-right"] = "右边"
    c["d-frontright"] = "右前方"
    # —— 距离：1~99 逐个数 + 几个整数档 ——
    # v1.1.30：纯数字单独合成时，IndexTTS 会在前导/字间吐 100~250ms 的 12~30% 低频残余
    # （实测「十二。」前导 260ms、「二十六。」字间 3 处）。加上「米」变成整句后消失
    # （「十二米。」1.51s 全干净、「二十六米。」只在开头留 120ms 静音）。
    # 所以数字段一律合成「N米。」，运行时直接播这一段，不再拼「数字 + 米」。
    for n in range(1, 100):
        c["n%d" % n] = num_cn(n) + "米。"
    for n, cn in ((100, "一百"), (120, "一百二"), (150, "一百五"), (180, "一百八"),
                  (200, "二百"), (250, "二百五"), (300, "三百"), (350, "三百五"),
                  (400, "四百"), (450, "四百五"), (500, "五百"), (600, "六百"),
                  (700, "七百"), (800, "八百"), (900, "九百")):
        c["n%d" % n] = cn + "米。"
    # —— 单位与动作 ——
    c["a-meter"] = "米"
    c["a-meter-after"] = "米后"
    # v1.1.30：掉头给三种说法，运行时随机挑一个（同一句反复播会腻，也掩盖单版的句尾残余）
    # 不加「请掉头。」—— 用户试听否掉了它；留下的两种实测含噪窗 22~24%，比单说「掉头」（32%）干净
    c["a-left"] = "左转"
    c["a-right"] = "右转"
    c["a-uturn"] = "掉头，往回走。"
    c["a-uturn2"] = "转身，往回走。"
    c["a-arrive"] = "到了"
    c["a-soon"] = "马上到"
    c["a-keep"] = "继续往前"
    c["a-blocked"] = "这条路走不通，绕一下"
    c["a-nopos"] = "先截一张图定位"
    c["a-nomap"] = "这张地图算不了路线"
    # —— 跨楼层 ——
    c["a-target-in"] = "目标在"
    c["a-stairs"] = "先找楼梯"
    c["a-otherfloor"] = "目标不在这层，先找楼梯"
    c["f-1"] = "一层"
    c["f-2"] = "二层"
    c["f-3"] = "三层"
    c["f-4"] = "四层"
    c["f-b"] = "地下层"
    # —— 开关反馈 ——
    c["a-on"] = "语音导航已打开"
    c["a-off"] = "语音导航已关闭"
    # —— 整句分段（v1.1.28）——
    # 拼接播报「左后方 + 三十 + 米」三段的间隙感太强，滢汐那边是 902 句整句预合成。
    # 我们改成：方向词 × 距离档录成整句，距离只留 5 的倍数，整体 8×19=152 句。
    # 运行时 voicePhraseId() 命中就播一段，没命中（如 35 米后右转）退回旧的三段拼法。
    for d_id, d_txt in DIRS.items():
        for m in SEG_METERS:
            c["p-%s-%d" % (d_id, m)] = d_txt + "，还有" + meter_cn(m) + "米。"
    return c


def synth(text, ref, emo="", alpha=0.0):
    body = {"text": text, "ref": ref, "emo": emo, "emo_alpha": alpha}
    req = urllib.request.Request(TTS, data=json.dumps(body).encode("utf-8"),
                                 headers={"Content-Type": "application/json"})
    return urllib.request.urlopen(req, timeout=300).read()


def trim_wav(raw, dst):
    """削掉句首气声 / 静音，留一点余量，写回 22050/16bit/mono（v1.1.29）。

    **句首判据只有一条：周期性（自相关），而且完全不看音量。** 这四类的 ac 分得很开：

        元音 / 浊辅音（m/n/l/r/v/z）  ac 0.78~0.95
        气声（IndexTTS 句首那口气）    ac 0.10~0.24
        s / sh / x 擦音                ac 0.10~0.30
        静音                          ac ≈ 0

    为什么不能看音量：「五」的 u 元音从静音渐强到 60% 要 0.3 秒，中间 0.1 秒只有 27~30%，
    再加一条「峰值 ≥45% 才算说话」就会把整个「五」切掉 —— ASR 直接把「五十六」听成「16」。
    **音量只能用来排除静音**（≥6% 即可），不能用来判断是不是人声。

    做法：
      ① 起点 = 前 1.5 秒内**连续两个** 30ms 窗「峰值 ≥6% 且 ac ≥0.45」的位置（连续两个是为了
         跳过元音与辅音交界处那一两帧过零抖动），再给 8ms 余量。
      ② 尾巴：从尾往前找最后一个「峰值 ≥15% 且过零率 <0.25」的 5ms 窗（句尾补的矮气声峰值
         4~10%、过零率 0.22~0.5，被挡在外面）。
      ③ 句首句尾各 FADE_MS 淡入淡出；**句中一律不动**（句中气口是呼吸，切了会断句）。
    """
    # 走内存：并发线程共用磁盘临时文件会互相覆盖
    with wave.open(io.BytesIO(raw), "rb") as w:
        nch, sw, rate, n = w.getnchannels(), w.getsampwidth(), w.getframerate(), w.getnframes()
        data = w.readframes(n)
    if sw != 2:
        raise SystemExit("意外的位深 %d" % sw)
    a = array.array("h")
    a.frombytes(data)
    if nch > 1:  # 取左声道
        a = array.array("h", a[0::nch])
    total = len(a)
    if total < rate // 10:
        _write_seg(a, rate, dst)
        return total / float(rate)

    peak = max(1, max(abs(x) for x in a))
    short = max(1, int(rate * 0.005))

    def win_at(k):
        return a[k:k + short]

    def pk(seg):
        return max(abs(x) for x in seg) if seg else 0

    def zcr(seg):
        if len(seg) < 2:
            return 0.0
        return sum(1 for t in range(1, len(seg)) if (seg[t - 1] < 0) != (seg[t] < 0)) / float(len(seg))

    # ---- 周期性（归一化自相关峰值，70~400Hz）----------------------------------
    long_w = max(2, int(rate * 0.030))
    lag_lo = max(2, int(rate / 400.0))
    lag_hi = max(lag_lo + 1, int(rate / 70.0))
    cache = {}

    def ac_seg(m, lo, hi):
        """归一化自相关峰值（70~400Hz）。"""
        if len(m) < hi + 2:
            return 0.0
        e = sum(float(x) * x for x in m)
        if e <= 0:
            return 0.0
        best = 0.0
        for lag in range(lo, hi):
            num = 0.0
            for idx in range(len(m) - lag):
                num += m[idx] * m[idx + lag]
            v = num / e
            if v > best:
                best = v
                if best >= 0.80:
                    break
        return best

    def periodic(k):
        if k in cache:
            return cache[k]
        cache[k] = ac_seg(a[k:k + long_w], lag_lo, lag_hi)
        return cache[k]

    # ---- ① 起点：第一个「周期性」的声音 ----------------------------------------
    # 只有一条判据：**周期性**（30ms 窗自相关 ≥0.45）。实测噪声窗 ac 0.10~0.30、元音 0.78~0.95，
    # 中间没有灰色地带；而音量完全不可靠 —— 「五」的 u 元音全程只有 27~30% 满幅，
    # 按「够响」判会把整个字切掉（n56 曾被削成「16」，ASR 直接听错）。
    # 要求**连续两个窗**都周期，避免元音与辅音交界的过零抖动被当成噪声。
    vw = int(rate * 0.030)
    vs = max(1, int(rate * 0.010))
    limit = max(vw, min(total - vw, int(rate * 1.50)))
    start_k = -1
    prev = -1
    for k in range(0, limit + 1, vs):
        s0 = a[k:k + vw]
        if len(s0) < vw:
            break
        if pk(s0) < peak * 0.06 or periodic(k) < 0.45:
            prev = -1
            continue
        if prev < 0:
            prev = k
            continue
        start_k = prev
        break
    i = 0
    if start_k >= 0:
        # 30ms 窗有 10ms 滞后（第一个窗必须整段落进元音），所以直接取 start_k，只给 8ms 余量。
        i = max(0, start_k - int(rate * 0.008))
    if i == 0:
        # 兜底：第一块「够响且过零率低」的 10ms 帧
        for k in range(0, max(1, total - short), short):
            s1 = win_at(k)
            if pk(s1) >= peak * 0.10 and zcr(s1) < 0.25:
                i = k
                break

    # ---- ③ 尾巴 --------------------------------------------------------------
    j = total - 1
    for k in range(total - short, max(i, 0), -short):
        s0 = win_at(k)
        if pk(s0) >= peak * 0.15 and zcr(s0) < 0.25:
            j = k + short - 1
            break
    if (j - i) < int(rate * 0.10):   # 切坏了就退回原样：宁可留气声，不能把话切没
        i, j = 0, total - 1

    pad = 0            # 起点侧不再留余量：左边刚被判定为气声/静音，留 55ms 等于又捞回来
    i = max(0, i - pad)
    j = min(total - 1, j + pad)
    seg = a[i:j + 1]
    fade = max(1, int(rate * FADE_MS / 1000))
    for k in range(min(fade, len(seg))):
        gain = k / float(fade)
        seg[k] = int(seg[k] * gain)
        seg[-1 - k] = int(seg[-1 - k] * gain)
    _write_seg(seg, rate, dst)
    return len(seg) / float(rate)

def main():
    only = None
    for arg in sys.argv[1:]:
        if arg.startswith("--only"):
            val = arg.split("=", 1)[1] if "=" in arg else sys.argv[sys.argv.index(arg) + 1]
            only = set(x.strip() for x in val.split(",") if x.strip())
    ref = active_ref()
    try:
        h = json.loads(urllib.request.urlopen(HEALTH, timeout=5).read().decode("utf-8", "replace"))
        if not h.get("ready"):
            raise SystemExit("语音服务没 ready：%s" % h)
        print("服务就绪，参考音色 = %s" % h.get("ref"))
    except SystemExit:
        raise
    except Exception as e:
        raise SystemExit("连不上 127.0.0.1:8138（%s）：先跑 "
                         r"D:\dafeiyu\indextts-voice\voice_service.py start" % e)

    clips = build_clips()
    if only:
        clips = {k: v for k, v in clips.items() if k in only}
    os.makedirs(OUT, exist_ok=True)
    items = sorted(clips.items())
    lock = threading.Lock()
    done, fail = [], []
    idx = [0]

    def worker():
        while True:
            with lock:
                if idx[0] >= len(items):
                    return
                k, text = items[idx[0]]
                idx[0] += 1
            dst = os.path.join(OUT, k + ".wav")
            for attempt in range(3):
                try:
                    raw = synth(text, ref)
                    dur = trim_wav(raw, dst)
                    with lock:
                        done.append({"id": k, "text": text, "dur": round(dur, 3),
                                     "bytes": os.path.getsize(dst)})
                    break
                except Exception as e:
                    if attempt == 2:
                        with lock:
                            fail.append((k, str(e)))
                    else:
                        time.sleep(1.5)

    t0 = time.time()
    ths = [threading.Thread(target=worker) for _ in range(WORKERS)]
    for t in ths:
        t.start()
    for t in ths:
        t.join()

    pack_path = os.path.join(OUT, "pack.json")
    prev = {}
    if os.path.exists(pack_path):
        try:
            prev = {x["id"]: x for x in json.load(open(pack_path, encoding="utf-8"))}
        except Exception:
            prev = {}
    for d in done:
        prev[d["id"]] = d
    ordered = [prev[k] for k in sorted(prev)]
    with open(pack_path, "w", encoding="utf-8") as f:
        json.dump(ordered, f, ensure_ascii=False, separators=(",", ":"))

    total = sum(x["bytes"] for x in ordered)
    print("完成 %d 段（失败 %d），耗时 %.0f 秒" % (len(done), len(fail), time.time() - t0))
    print("包内共 %d 段，%.2f MB，索引 %s" % (len(ordered), total / 1048576.0, pack_path))
    for k, e in fail:
        print("  失败: %s (%s)" % (k, e))
    if fail:
        sys.exit(1)


if __name__ == "__main__":
    main()
