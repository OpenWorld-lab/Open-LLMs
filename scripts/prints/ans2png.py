import sys, re, os
from PIL import Image, ImageDraw, ImageFont

src, out, title = sys.argv[1], sys.argv[2], sys.argv[3]
S = 2                      # escala (imagem nítida)
FS = 15 * S
font = ImageFont.truetype(r"C:\Windows\Fonts\CascadiaMono.ttf", FS)
bfont = font
try:
    bfont = ImageFont.truetype(r"C:\Windows\Fonts\CascadiaMono.ttf", FS)
    bfont.set_variation_by_name("Bold")
except Exception:
    pass
asc, desc = font.getmetrics()
CW = round(font.getlength("M"))
CH = asc + desc + 2 * S
DEF_FG, DEF_BG = (208, 212, 218), (13, 15, 18)

base = [(0,0,0),(205,49,49),(13,188,121),(229,229,16),(36,114,200),(188,63,188),(17,168,205),(229,229,229),
        (102,102,102),(241,76,76),(35,209,139),(245,245,67),(59,142,234),(214,112,214),(41,184,219),(229,229,229)]
pal = list(base)
for r in range(6):
    for g in range(6):
        for b in range(6):
            f = lambda x: 0 if x == 0 else 55 + x * 40
            pal.append((f(r), f(g), f(b)))
for i in range(24):
    v = 8 + i * 10; pal.append((v, v, v))

def parse(txt):
    rows = []
    for line in txt.split("\n"):
        cells = []; fg = bg = None; bold = ital = False; pos = 0
        for m in list(re.finditer(r"\x1b\[([0-9;?]*)([a-zA-Z])", line)) + [None]:
            end = m.start() if m else len(line)
            for ch in line[pos:end]:
                cells.append((ch, fg, bg, bold, ital))
            if not m: break
            pos = m.end()
            if m.group(2) != "m": continue
            ps = [int(x) if x.isdigit() else 0 for x in m.group(1).split(";")] if m.group(1) else [0]
            i = 0
            while i < len(ps):
                p = ps[i]
                if p == 0: fg = bg = None; bold = ital = False
                elif p == 1: bold = True
                elif p == 3: ital = True
                elif p == 22: bold = False
                elif p == 23: ital = False
                elif p == 39: fg = None
                elif p == 49: bg = None
                elif p in (38, 48):
                    if ps[i+1] == 2: c = tuple(ps[i+2:i+5]); i += 4
                    else: c = pal[ps[i+2]]; i += 2
                    if p == 38: fg = c
                    else: bg = c
                elif 30 <= p <= 37: fg = base[p-30]
                elif 90 <= p <= 97: fg = base[p-90+8]
                elif 40 <= p <= 47: bg = base[p-40]
                i += 1
        rows.append(cells)
    return rows

rows = parse(open(src, encoding="utf-8").read())
cols = max(len(r) for r in rows)
PAD, BAR = 28 * S, 34 * S
W, H = cols * CW + 2 * PAD, len(rows) * CH + BAR + 2 * PAD
img = Image.new("RGB", (W + 80 * S, H + 80 * S), (11, 12, 16))
# fundo em degrade suave da marca
grad = Image.new("RGB", img.size)
gd = ImageDraw.Draw(grad)
for y in range(img.size[1]):
    t = y / img.size[1]
    gd.line([(0, y), (img.size[0], y)], fill=(int(14 + 10 * (1 - t)), int(24 + 30 * (1 - t)), int(48 + 60 * (1 - t))))
img = grad
d = ImageDraw.Draw(img)
ox, oy = 40 * S, 40 * S
d.rounded_rectangle([ox, oy, ox + W, oy + H], radius=12 * S, fill=DEF_BG, outline=(40, 46, 56), width=S)
d.rounded_rectangle([ox, oy, ox + W, oy + BAR], radius=12 * S, fill=(24, 27, 33))
d.rectangle([ox, oy + BAR - 12 * S, ox + W, oy + BAR], fill=(24, 27, 33))
for i, c in enumerate([(240, 92, 102), (242, 183, 74), (54, 201, 118)]):
    cx, cy = ox + 22 * S + i * 20 * S, oy + BAR // 2
    d.ellipse([cx - 6 * S, cy - 6 * S, cx + 6 * S, cy + 6 * S], fill=c)
tw = font.getlength(title) * 0.8
small = ImageFont.truetype(r"C:\Windows\Fonts\CascadiaMono.ttf", int(FS * 0.8))
d.text((ox + W / 2 - tw / 2, oy + BAR / 2 - FS * 0.45), title, font=small, fill=(134, 140, 152))
x0, y0 = ox + PAD, oy + BAR + PAD // 2
d.rectangle([ox + 1, oy + BAR, ox + W - 1, oy + H - 12 * S], fill=DEF_BG)

for r, cells in enumerate(rows):
    for c, (ch, fg, bg, bold, ital) in enumerate(cells):
        x, y = x0 + c * CW, y0 + r * CH
        if bg:
            d.rectangle([x, y, x + CW - 1, y + CH - 1], fill=bg)
        col = fg or DEF_FG
        if ch == " ":
            continue
        if ch == "█": d.rectangle([x, y, x + CW - 1, y + CH - 1], fill=col)
        elif ch == "▀": d.rectangle([x, y, x + CW - 1, y + CH // 2 - 1], fill=col)
        elif ch == "▄": d.rectangle([x, y + CH // 2, x + CW - 1, y + CH - 1], fill=col)
        elif ch == "▌": d.rectangle([x, y, x + CW // 2 - 1, y + CH - 1], fill=col)
        elif ch == "▏": d.rectangle([x, y + 2 * S, x + S, y + CH - 2 * S], fill=col)
        else:
            d.text((x, y + S), ch, font=bfont if bold else font, fill=col)
img.save(out, optimize=True)
print(out, img.size)
