# Six crafted icon concepts around "a person's traces, kept in one place". Writes craft/NN-name.png + sheet.png.
import math, os, random
from PIL import Image, ImageDraw, ImageFilter, ImageChops, ImageFont

N = 1024; K = 2; M = N*K
here = os.path.dirname(os.path.abspath(__file__)); out = os.path.join(here, "craft"); os.makedirs(out, exist_ok=True)
def H(s): s = s.lstrip("#"); return tuple(int(s[i:i+2], 16) for i in (0, 2, 4))
def mix(a, b, t): return tuple(a[i] + (b[i]-a[i])*t for i in range(len(a)))
def S(v): return v*K

def grad(c1, c2, angle=0):
    img = Image.new("RGB", (M, M)); d = ImageDraw.Draw(img)
    for y in range(M): d.line([(0, y), (M, y)], fill=tuple(int(v) for v in mix(c1, c2, y/M)))
    return img.convert("RGBA")
def squircle_mask(m=100, r=185):
    mk = Image.new("L", (M, M), 0); ImageDraw.Draw(mk).rounded_rectangle([S(m), S(m), S(N-m), S(N-m)], S(r), fill=255); return mk
def layer(): return Image.new("RGBA", (M, M), (0, 0, 0, 0))
def bez(p0, p1, p2, p3, n=200):
    return [tuple((1-t)**3*p0[i] + 3*(1-t)**2*t*p1[i] + 3*(1-t)*t**2*p2[i] + t**3*p3[i] for i in (0, 1)) for t in [j/n for j in range(n+1)]]
def stroke(img, pts, wfn, cfn):
    d = ImageDraw.Draw(img); n = len(pts)
    for i, (x, y) in enumerate(pts):
        t = i/(n-1); r = wfn(t)/2; c = cfn(t)
        d.ellipse([S(x-r), S(y-r), S(x+r), S(y+r)], fill=tuple(int(v) for v in c) + (255,))
def screen(base, top):
    a = base.convert("RGB"); b = top.convert("RGB"); r = ImageChops.screen(a, b).convert("RGBA")
    r.putalpha(base.split()[3]); return r
def glow(src, radius, strength=1.0):
    g = src.filter(ImageFilter.GaussianBlur(S(radius)))
    if strength != 1.0: g = g.point(lambda v: min(255, int(v*strength)))
    return g
def finish(bg, content=None, shade=True):
    img = bg.copy()
    if content is not None: img.alpha_composite(content)
    mk = squircle_mask()
    out_ = Image.new("RGBA", (M, M), (0, 0, 0, 0)); out_.paste(img, (0, 0), mk)
    if shade:  # soft top rim light
        rim = Image.new("RGBA", (M, M), (0, 0, 0, 0)); d = ImageDraw.Draw(rim)
        d.rounded_rectangle([S(100), S(100), S(N-100), S(N-100)], S(185), outline=(255, 255, 255, 46), width=S(3))
        rim = ImageChops.multiply(rim, Image.merge("RGBA", (mk,)*4)); out_.alpha_composite(rim)
    return out_.resize((N, N), Image.LANCZOS)

# 1. light painting: a long-exposure ribbon of light with a hot head
def c1():
    bg = grad(H("0b1033"), H("020512")); L = layer()
    pts = bez((250, 760), (230, 330), (700, 900), (770, 330))
    stroke(L, pts, lambda t: 10 + 46*t**1.4, lambda t: mix(H("6d28d9"), H("67e8f9"), t))
    core = layer(); stroke(core, pts, lambda t: 4 + 22*t**1.4, lambda t: mix(H("c4b5fd"), H("ffffff"), t))
    G = layer(); G.alpha_composite(glow(L, 34, 2.0)); G.alpha_composite(glow(L, 12, 1.6)); G.alpha_composite(L); G.alpha_composite(core)
    hx, hy = pts[-1]
    hd = layer(); ImageDraw.Draw(hd).ellipse([S(hx-34), S(hy-34), S(hx+34), S(hy+34)], fill=(200, 245, 255, 255))
    G.alpha_composite(hd.filter(ImageFilter.GaussianBlur(S(30))).point(lambda v: min(255, int(v*2.4))))
    G.alpha_composite(hd.filter(ImageFilter.GaussianBlur(S(9))))
    ImageDraw.Draw(G).ellipse([S(hx-21), S(hy-21), S(hx+21), S(hy+21)], fill=(255, 255, 255, 255))
    G = G.filter(ImageFilter.GaussianBlur(1.2))
    return finish(bg, G)

# 2. many threads (platforms) braided into one line that ends in a dot
def c2():
    bg = grad(H("18181b"), H("09090b")); L = layer()
    cols = ["fb7185", "fb923c", "facc15", "4ade80", "22d3ee", "818cf8", "e879f9"]
    ends = (520, 512); 
    for i, c in enumerate(cols):
        y0 = 250 + i*88
        pts = bez((190, y0), (400, y0), (400, 512 + (i-3)*6), (560, 512 + (i-3)*4))
        stroke(L, pts, lambda t: 16 - 6*t, lambda t, c=c: mix(H(c), (255, 255, 255), t**3*0.7))
    G = layer(); G.alpha_composite(glow(L, 10, 1.4)); G.alpha_composite(L)
    d = ImageDraw.Draw(G)
    pts = bez((540, 512), (640, 512), (700, 512), (770, 512)); stroke(G, pts, lambda t: 40, lambda t: (255, 255, 255))
    for r, a in ((96, 30), (70, 60)): d.ellipse([S(770-r), S(512-r), S(770+r), S(512+r)], fill=(255, 255, 255, a))
    d.ellipse([S(770-46), S(512-46), S(770+46), S(512+46)], fill=(255, 255, 255, 255))
    return finish(bg, G)

# 3. amber: a path preserved in resin
def c3():
    bg = grad(H("2a1408"), H("120805")); G = layer()
    slab = Image.new("L", (M, M), 0); ImageDraw.Draw(slab).rounded_rectangle([S(230), S(200), S(794), S(824)], S(230), fill=255)
    sh = Image.new("RGBA", (M, M), (0, 0, 0, 0)); sh.paste((0, 0, 0, 170), (0, 0), slab.filter(ImageFilter.GaussianBlur(S(30))).transform((M, M), Image.AFFINE, (1, 0, 0, 0, 1, -S(26))))
    G.alpha_composite(sh)
    amb = Image.new("RGBA", (M, M)); d = ImageDraw.Draw(amb)
    for y in range(M): d.line([(0, y), (M, y)], fill=tuple(int(v) for v in mix(H("ffc24a"), H("c2410c"), max(0, min(1, (y - S(200))/S(624))))) + (255,))
    G.paste(amb, (0, 0), slab)
    inner = layer(); di = ImageDraw.Draw(inner)
    pts = bez((330, 700), (330, 420), (600, 760), (690, 330))
    stroke(inner, pts, lambda t: 8 + 14*t, lambda t: mix(H("5a1e06"), H("2b0d02"), t))
    for t in (0.0, 0.33, 0.66, 1.0):
        x, y = pts[int(t*200)]; di.ellipse([S(x-20), S(y-20), S(x+20), S(y+20)], fill=H("2b0d02") + (255,))
    inner = inner.filter(ImageFilter.GaussianBlur(1.5)); lay = layer(); lay.paste(inner, (0, 0), slab); G.alpha_composite(lay)
    # inner shade and gloss
    edge = ImageChops.subtract(slab, slab.filter(ImageFilter.GaussianBlur(S(40)))); rim = layer(); rim.paste((120, 40, 0, 140), (0, 0), edge.point(lambda v: min(255, v*3))); G.alpha_composite(rim)
    gl = layer(); dg = ImageDraw.Draw(gl); dg.ellipse([S(290), S(240), S(560), S(420)], fill=(255, 255, 255, 120)); gl = gl.filter(ImageFilter.GaussianBlur(S(18)))
    m2 = layer(); m2.paste(gl, (0, 0), slab); G.alpha_composite(m2)
    dg2 = ImageDraw.Draw(G); dg2.arc([S(262), S(232), S(762), S(792)], 200, 250, fill=(255, 255, 255, 150), width=S(8))
    return finish(bg, G)

# 4. four glass slices of time with one line passing through all of them
def c4():
    bg = grad(H("1e1b4b"), H("0f0a2e")); G = layer(); d = ImageDraw.Draw(G)
    cols = [("f9a8d4", 90), ("a5b4fc", 100), ("67e8f9", 110), ("86efac", 120)]
    base_y = [640, 520, 400, 280]
    for (c, a), y in zip(cols, base_y):
        poly = [(512, y - 120), (800, y), (512, y + 120), (224, y)]
        sh = layer(); ImageDraw.Draw(sh).polygon([(S(x), S(yy + 36)) for x, yy in poly], fill=(0, 0, 0, 70)); G.alpha_composite(sh.filter(ImageFilter.GaussianBlur(S(14))))
        pl = layer(); dp = ImageDraw.Draw(pl); dp.polygon([(S(x), S(yy)) for x, yy in poly], fill=H(c) + (a,)); dp.line([(S(x), S(yy)) for x, yy in poly + [poly[0]]], fill=(255, 255, 255, 190), width=S(5)); G.alpha_composite(pl)
    pts = [(512, 760), (512, 200)]
    d = ImageDraw.Draw(G); d.line([(S(512), S(780)), (S(512), S(190))], fill=(255, 255, 255, 235), width=S(12))
    for y in base_y: d.ellipse([S(512-26), S(y-26), S(512+26), S(y+26)], fill=(255, 255, 255, 255)); d.ellipse([S(512-10), S(y-10), S(512+10), S(y+10)], fill=H("1e1b4b") + (255,))
    return finish(bg, G)

# 5. topographic contours with a single marked point
def c5():
    bg = grad(H("0f3d2e"), H("072118")); G = layer(); d = ImageDraw.Draw(G)
    random.seed(5); ph = [random.random()*6.28 for _ in range(4)]
    for i in range(15):
        base = 330 - i*21; pts = []
        for k in range(181):
            a = k*2*math.pi/180
            r = base*(1 + 0.10*math.sin(2*a + ph[0] + i*0.12) + 0.06*math.sin(3*a + ph[1]) + 0.04*math.sin(5*a + ph[2] - i*0.1))
            pts.append((S(500 + r*math.cos(a)*1.02), S(540 + r*math.sin(a)*0.92)))
        c = mix(H("fde68a"), H("fb923c"), i/14) if i % 5 == 4 else mix(H("86efac"), H("14532d"), i/14)
        d.line(pts, fill=tuple(int(v) for v in c) + (255 if i % 5 == 4 else 190,), width=S(7 if i % 5 == 4 else 4), joint="curve")
    G.alpha_composite(glow(G, 8, 0.7))
    d = ImageDraw.Draw(G); 
    for r, a in ((70, 50), (46, 120)): d.ellipse([S(560-r), S(430-r), S(560+r), S(430+r)], fill=(253, 224, 71, a))
    d.ellipse([S(560-24), S(430-24), S(560+24), S(430+24)], fill=(255, 250, 220, 255))
    return finish(bg, G)

# 6. letterpress "a": bowl + stem, the stem trails off into a path with a dot
def c6():
    bg = grad(H("efe7d6"), H("d8ccb0")); paper = bg.copy()
    mask = Image.new("L", (M, M), 0); d = ImageDraw.Draw(mask)
    d.ellipse([S(250), S(380), S(610), S(740)], outline=255, width=S(104))
    d.rounded_rectangle([S(590), S(330), S(694), S(700)], S(52), fill=255)
    pts = bez((642, 690), (642, 800), (760, 820), (790, 700), 80)
    for x, y in pts: d.ellipse([S(x-34), S(y-34), S(x+34), S(y+34)], fill=255)
    d.ellipse([S(790-62), S(700-62), S(790+62), S(700+62)], fill=255)
    G = layer()
    dark = Image.new("RGBA", (M, M), (60, 40, 20, 255)); hi = Image.new("RGBA", (M, M), (255, 255, 255, 255))
    off = lambda m, dx, dy: m.transform((M, M), Image.AFFINE, (1, 0, -S(dx), 0, 1, -S(dy)))
    sh = layer(); sh.paste(dark, (0, 0), off(mask, -5, -6).filter(ImageFilter.GaussianBlur(S(4)))); G.alpha_composite(sh)
    hl = layer(); hl.paste(hi, (0, 0), off(mask, 6, 7).filter(ImageFilter.GaussianBlur(S(3)))); G.alpha_composite(hl)
    ink = Image.new("RGBA", (M, M)); di = ImageDraw.Draw(ink)
    for y in range(M): di.line([(0, y), (M, y)], fill=tuple(int(v) for v in mix(H("2b3a8c"), H("172554"), y/M)) + (255,))
    G.paste(ink, (0, 0), mask)
    dot = layer(); ImageDraw.Draw(dot).ellipse([S(790-62), S(700-62), S(790+62), S(700+62)], fill=H("ea580c") + (255,)); G.alpha_composite(dot)
    return finish(bg, G)

if os.environ.get("ATRACE_ICON_ONLY"):
    c1().save(os.path.join(here, "..", "app-1024.png")); raise SystemExit
names = ["light", "threads", "amber", "glass", "contour", "letterpress"]
sheet = Image.new("RGB", (3*520, 2*560), (230, 230, 236)); sd = ImageDraw.Draw(sheet)
try: lab = ImageFont.truetype("/System/Library/Fonts/Helvetica.ttc", 30)
except Exception: lab = None
for i, (f, nm) in enumerate(zip((c1, c2, c3, c4, c5, c6), names)):
    img = f(); img.save(os.path.join(out, f"{i+1:02d}-{nm}.png"))
    t = img.resize((500, 500), Image.LANCZOS); x, y = (i % 3)*520 + 10, (i // 3)*560 + 10
    sheet.paste(t, (x, y), t); sd.text((x + 200, y + 510), f"{i+1}  {nm}", fill=(30, 30, 30), font=lab)
sheet.save(os.path.join(out, "sheet.png")); print("ok")
