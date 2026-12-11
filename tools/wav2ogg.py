# -*- coding: utf-8 -*-
"""把 voice/*.wav 批量转成同名的 .ogg（Opus 32k / 24kHz / 单声道）。

产物写在 voice/ 下，原 wav 保留在原地供比对；加 --replace 才删 wav。
pack.json 的 bytes 会被重算成 ogg 的真实字节数，dur 保持生成器给的时长。

为什么要重采样到 24 kHz：libopus 只接受 8/12/16/24/48 kHz，
语言片段本来就只有 22.05 kHz 的信息量，24 kHz 是能收的最小一档。
"""
import json
import os
import subprocess
import sys

sys.stdout.reconfigure(encoding="utf-8")

BASE = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
VOICE = os.path.join(BASE, "voice")
FFMPEG = r"D:\dafeiyu\ffmpeg\bin\ffmpeg.exe"
BITRATE = "32k"
RATE = "24000"

def main():
    replace = "--replace" in sys.argv
    if not os.path.exists(FFMPEG):
        print("找不到 ffmpeg: %s" % FFMPEG)
        return 1
    pack_path = os.path.join(VOICE, "pack.json")
    pack = json.load(open(pack_path, encoding="utf-8"))
    done = fail = 0
    old_total = new_total = 0
    for it in pack:
        wid = it["id"]
        src = os.path.join(VOICE, wid + ".wav")
        dst = os.path.join(VOICE, wid + ".ogg")
        if not os.path.exists(src):
            print("缺源文件 %s" % src)
            fail += 1
            continue
        old_total += os.path.getsize(src)
        subprocess.run(
            [FFMPEG, "-y", "-hide_banner", "-loglevel", "error", "-i", src,
             "-c:a", "libopus", "-b:a", BITRATE, "-ac", "1", "-ar", RATE, dst],
            check=False)
        if os.path.exists(dst) and os.path.getsize(dst) > 0:
            it["bytes"] = os.path.getsize(dst)
            new_total += it["bytes"]
            done += 1
            if replace:
                os.remove(src)
        else:
            print("转换失败 %s" % wid)
            fail += 1
    json.dump(pack, open(pack_path, "w", encoding="utf-8"), ensure_ascii=False, separators=(",", ":"))
    print("成功 %d / 失败 %d" % (done, fail))
    print("wav %.1f MB -> ogg %.1f MB（-%.0f%%）" % (
        old_total / 1048576, new_total / 1048576, (1 - new_total / max(old_total, 1)) * 100))
    print("pack.json 已回写 %s" % pack_path)
    return 0 if fail == 0 else 1

if __name__ == "__main__":
    sys.exit(main())
