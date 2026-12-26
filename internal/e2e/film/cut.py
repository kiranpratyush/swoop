#!/usr/bin/env python3
"""Cuts the takes of TestFilm... into a video: cut.py TAKES_DIR PLAN.json OUT.mp4

The plan lists cards ({"card": [title, lines...], "for": seconds}) and scenes ({"take":
name, "from": s, "to": s, "title": text, "says": [[from, to, text]], "clock": [from, to],
"answer": [from, text], "fast": [from, to, times], "blur": [[from, to, x, y, w, h]],
"notes": [[from, to, text]]}). All times are those of the recording. "take" may be two
names, shown side by side. Needs ffmpeg and ImageMagick."""
import json, os, shutil, subprocess, sys, tempfile
from concurrent.futures import ThreadPoolExecutor

W, H, FPS = 1920, 1080, 30
FONT = "Adwaita Sans"
takes, plan, out = sys.argv[1], json.load(open(sys.argv[2])), sys.argv[3]
tmp = tempfile.mkdtemp()


def run(*a):
    r = subprocess.run(a, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    if r.returncode:
        sys.exit("%s\n%s" % (" ".join(a)[:3000], r.stderr[-3000:]))


def backdrop(name, *draw):
    to = os.path.join(tmp, name + ".png")
    # Two soft lights, drawn small and blown up, with grain against banding.
    run("magick", "-size", "240x135", "xc:#14141d", "-fill", "#46304f", "-draw", "circle 20,5 60,30", "-fill", "#5c3a30", "-draw", "circle 230,135 185,110",
        "-blur", "0x32", "-resize", "%dx%d!" % (W, H), "-attenuate", "0.04", "+noise", "Gaussian", *draw, "-depth", "8", to)
    return to


def words(text, size, colour, x, y, gravity="northwest", bold=False):
    return ["-font", "/usr/share/fonts/liberation/LiberationSans-%s.ttf" % ("Bold" if bold else "Regular"), "-pointsize", str(size), "-fill", colour, "-gravity", gravity, "-annotate", "+%d+%d" % (x, y), text]


def boxes(n):  # where the recordings go: x, y, w, h
    return [(160, 32, 1600, 900)] if n == 1 else [(32, 200, 912, 513), (976, 200, 912, 513)]


def at(t):
    t = max(0, t)
    return "%d:%02d:%05.2f" % (t // 3600, t // 60 % 60, t % 60)


def ass(events, name):
    head = """[Script Info]
ScriptType: v4.00+
PlayResX: %d
PlayResY: %d
WrapStyle: 0

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: say,%s,38,&H00F3EDEE,0,0,0,0,0,0,0,100,100,0,0,1,0,0,4,0,0,0,1
Style: answer,%s,33,&H0094ABE0,0,0,0,0,0,0,0,100,100,0,0,1,0,0,4,0,0,0,1
Style: clock,JetBrains Mono,44,&H00F3EDEE,0,0,0,1,0,0,0,100,100,0,0,1,0,0,6,0,0,0,1
Style: small,%s,22,&H00B59C9A,0,0,0,0,0,0,0,100,100,0,0,1,0,0,6,0,0,0,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
""" % (W, H, FONT, FONT, FONT)
    p = os.path.join(tmp, name + ".ass")
    open(p, "w").write(head + "".join("Dialogue: 0,%s,%s,%s,,%d,%d,0,,%s\n" % (at(a), at(b), style, ml, mr, text) for a, b, style, ml, mr, text in events))
    return p


def card(i, s):
    title, *lines = s["card"]
    size = s.get("size", 140)
    draw = words(title, size, "#eeedf3", 0, -110, "center", True)
    for n, l in enumerate(lines):
        draw += words(l, 44 if n == 0 else 30, "#e0ab94" if n == 0 else "#a9abc2", 0, 20 + 62 * n, "center")
    png, to = backdrop("card%d" % i, *draw), os.path.join(tmp, "%03d.mkv" % i)
    d = s["for"]
    run("ffmpeg", "-y", "-loop", "1", "-framerate", str(FPS), "-t", str(d), "-i", png, "-f", "lavfi", "-t", str(d), "-i", "anullsrc=r=48000:cl=stereo",
        "-vf", "fade=in:0:12,fade=out:st=%f:d=0.4,format=yuv420p" % (d - 0.4), "-c:v", "libx264", "-crf", "14", "-preset", "fast", "-c:a", "pcm_s16le", to)
    return to, d


def scene(i, s):
    names = s["take"] if isinstance(s["take"], list) else [s["take"]]
    a, b = s["from"], s["to"]
    fa, fb, times = s.get("fast", [b, b, 1])
    # The recording's time to the video's.
    def T(t):
        return min(t, fa) - a + max(0, min(t, fb) - fa) / times + max(0, t - fb)
    length = T(b)
    bs = boxes(len(names))
    draw = []
    for x, y, w, h in bs:
        draw += ["(", "-size", "%dx%d" % (W, H), "xc:none", "-fill", "#000c", "-draw", "roundrectangle %d,%d %d,%d 18,18" % (x, y + 14, x + w, y + h + 14), "-blur", "0x26", ")", "-gravity", "northwest", "-geometry", "+0+0", "-composite",
                 "-fill", "#ffffff30", "-draw", "roundrectangle %d,%d %d,%d 17,17" % (x - 1, y - 1, x + w, y + h)]
    if len(names) > 1:
        draw += words(s["title"], 46, "#eeedf3", 0, 62, "north", True)
        for (x, y, _, _), l in zip(bs, s.get("labels", names)):
            draw += words(l, 26, "#e0ab94", x + 8, y - 42)
    back = backdrop("back%d" % i, *draw)
    mask = os.path.join(tmp, "mask%d.png" % i)
    run("magick", "-size", "%dx%d" % bs[0][2:], "xc:black", "-fill", "white", "-draw", "roundrectangle 0,0 %d,%d 16,16" % (bs[0][2] - 1, bs[0][3] - 1), mask)
    ev, top = [], (1000 if len(names) == 1 else 830)
    left, right = 176, 420
    pos = lambda x, y, t: "{\\an%d\\pos(%d,%d)\\fad(150,150)}%s" % (4, x, y, t)
    for f, t, text in s.get("says", []):
        ev.append((T(f), T(t), "say", left, right, pos(left, top, text)))
    for f, t, text in s.get("notes", []):
        ev.append((T(f), T(t), "answer", left, right, pos(left, top + 48, text)))
    if "answer" in s:
        f, text = s["answer"]
        ev.append((T(f), length, "answer", left, right, pos(left, top, text)))
    if "clock" in s:
        f, t = s["clock"]
        n, x = T(f), W - 176
        while n < T(t):  # what it shows is the recording's time
            r = n + a if n <= T(fa) else (fa + (n - T(fa)) * times if n <= T(fb) else fb + n - T(fb))
            ev.append((n, min(n + 0.1, T(t)), "clock", 0, 0, "{\\an6\\pos(%d,%d)}%.1f s" % (x, top - 6, r - f)))
            n += 0.1
        ev.append((T(t), length, "clock", 0, 0, "{\\an6\\pos(%d,%d)\\c&H9AB59D&}%.1f s" % (x, top - 6, t - f)))
        ev.append((T(f), length, "small", 0, 0, "{\\an6\\pos(%d,%d)}%s" % (x, top + 34, s.get("since", "since the last word"))))
    if times != 1:
        ev.append((T(fa), T(fb), "small", 0, 0, "{\\an6\\pos(%d,%d)\\c&H94ABE0&\\b1}%g× speed" % (W - 176, top + (62 if "clock" in s else 0), times)))
    subs = ass(ev, "s%d" % i)
    inputs, f = ["-loop", "1", "-framerate", str(FPS), "-i", back, "-loop", "1", "-framerate", str(FPS), "-i", mask], ""
    last = "[0:v]"
    for k, (n, (x, y, w, h)) in enumerate(zip(names, bs)):
        off = s.get("offsets", [0] * len(names))[k]
        inputs += ["-ss", str(a + off), "-t", str(b - a), "-i", os.path.join(takes, n + ".mkv")]
        v = "[%d:v]setpts=PTS-STARTPTS" % (2 + k)
        for j, (f0, f1, bx, by, bw, bh) in enumerate(s.get("blur", [])):
            f += "%s,split[u%d%d][v%d%d];[v%d%d]crop=%d:%d:%d:%d,gblur=sigma=22[w%d%d];" % (v, k, j, k, j, k, j, bw, bh, bx, by, k, j)
            v = "[u%d%d][w%d%d]overlay=%d:%d:enable='between(t,%f,%f)'" % (k, j, k, j, bx, by, f0 - a, f1 - a)
        warp = "PTS" if times == 1 else "'if(lt(T,%f),PTS,if(lt(T,%f),(%f+(T-%f)/%f)/TB,(%f+T-%f)/TB))'" % (fa - a, fb - a, fa - a, fa - a, times, T(fb), fb - a)
        f += "%s,setpts=%s,fps=%d,scale=%d:%d:flags=lanczos,format=yuva420p[r%d];" % (v, warp, FPS, w, h, k)
    f += "[1:v]format=gray,split=%d%s;" % (len(names), "".join("[m%d]" % k for k in range(len(names))))
    for k, (x, y, w, h) in enumerate(bs):
        f += "[r%d][m%d]alphamerge[c%d];%s[c%d]overlay=%d:%d:eof_action=repeat[o%d];" % (k, k, k, last, k, x, y, k)
        last = "[o%d]" % k
    f += "%sass=%s,fade=in:0:8,fade=out:st=%f:d=0.27,format=yuv420p[v]" % (last, subs, length - 0.27)
    wav = os.path.join(takes, names[0] + ".wav")
    lines = json.load(open(os.path.join(takes, names[0] + ".json")))
    heard = next(l["At"] for l in lines if l["Text"].startswith("Listening"))  # when the microphone, a file, starts
    if s.get("silent"):
        inputs += ["-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono"]
        sound = "anull"
    else:
        inputs += ["-f", "s16le", "-ar", "16000", "-ac", "1", "-i", wav + ".raw"]
        open(wav + ".raw", "wb").write(open(wav, "rb").read()[44:])
        d = heard - a
        sound = ("adelay=%d:all=1" % (d * 1000)) if d > 0 else ("atrim=start=%f,asetpts=PTS-STARTPTS" % -d)
    f += ";[%d:a]%s,volume=1.5,apad,atrim=0:%f,aresample=48000,pan=stereo|c0=c0|c1=c0[a]" % (2 + len(names), sound, length)
    to = os.path.join(tmp, "%03d.mkv" % i)
    run("ffmpeg", "-y", *inputs, "-filter_complex", f, "-map", "[v]", "-map", "[a]", "-t", str(length), "-c:v", "libx264", "-crf", "14", "-preset", "fast", "-c:a", "pcm_s16le", to)
    return to, length


with ThreadPoolExecutor(3) as pool:
    parts = list(pool.map(lambda x: card(*x) if "card" in x[1] else scene(*x), enumerate(plan["scenes"])))
total = sum(d for _, d in parts)
open(os.path.join(tmp, "list"), "w").write("".join("file '%s'\n" % p for p, _ in parts))
# A quiet pad of four chords under it all.
chords = [(110, 164.81, 220, 261.63, 329.63), (87.31, 130.81, 220, 261.63, 349.23), (130.81, 196, 261.63, 329.63, 392), (98, 146.83, 246.94, 293.66, 392)]
bar = 8
pad = "+".join("(%s)*pow(sin(PI*clip((mod(t+%d,%d))/%d,0,1)),0.7)" % ("+".join("sin(2*PI*%.2f*t+%d*sin(2*PI*0.1*t))/%d" % (f, k % 2, k + 2) for k, f in enumerate(c)), (4 - n) * bar - bar // 2, 4 * bar, 1.5 * bar) for n, c in enumerate(chords))
run("ffmpeg", "-y", "-f", "concat", "-safe", "0", "-i", os.path.join(tmp, "list"), "-f", "lavfi", "-t", str(total), "-i", "aevalsrc='%s':s=48000" % pad.replace(",", "\\,"),
    "-filter_complex", "[1:a]lowpass=f=900,volume=0.035,aecho=0.8:0.7:90|170:0.3|0.2,afade=in:0:d=2,afade=out:st=%f:d=3,pan=stereo|c0=c0|c1=c0[m];[0:a][m]amix=inputs=2:normalize=0,alimiter=limit=0.95[a]" % (total - 3),
    "-map", "0:v", "-map", "[a]", "-c:v", "libx264", "-crf", str(plan.get("crf", 20)), "-preset", "slow", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart", "-t", str(total), out)
shutil.rmtree(tmp)
print(out, "%.1f s" % total)
