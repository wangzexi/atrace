# Menu-bar template icon: the same tapered trail and head, in black on transparent. Writes tray.png (36px = 18pt @2x).
import os
from PIL import Image, ImageDraw
here = os.path.dirname(os.path.abspath(__file__))
def bez(p0, p1, p2, p3, n=300):
    return [tuple((1-t)**3*p0[i] + 3*(1-t)**2*t*p1[i] + 3*(1-t)*t**2*p2[i] + t**3*p3[i] for i in (0, 1)) for t in [j/n for j in range(n+1)]]
def render(px, k=16):
    big = px*k
    img = Image.new("RGBA", (big, big), (0, 0, 0, 0)); d = ImageDraw.Draw(img)
    pts = bez((250, 760), (230, 330), (700, 900), (770, 330))
    # map the 1024 art box (x 200..820, y 260..800) into the icon with a small margin
    x0, y0, w, h = 190, 250, 640, 580
    s = big*0.9/max(w, h); ox = (big - w*s)/2; oy = (big - h*s)/2
    for i, (x, y) in enumerate(pts):
        t = i/(len(pts)-1)
        r = (1.3 + 2.4*t**1.2)*(px/36)*k/2
        X, Y = ox + (x-x0)*s, oy + (y-y0)*s
        d.ellipse([X-r, Y-r, X+r, Y+r], fill=(0, 0, 0, 255))
    X, Y = ox + (pts[-1][0]-x0)*s, oy + (pts[-1][1]-y0)*s; r = px*k*0.105
    d.ellipse([X-r, Y-r, X+r, Y+r], fill=(0, 0, 0, 255))
    return img.resize((px, px), Image.LANCZOS)
render(36).save(os.path.join(here, "..", "tray.png"))
if __name__ == "__main__":
    sheet = Image.new("RGBA", (420, 160), (236, 236, 240, 255)); dark = Image.new("RGBA", (200, 160), (40, 40, 44, 255))
    t = render(36); big = render(144)
    sheet.paste(big, (10, 8), big); sheet.paste(t, (170, 20), t)
    inv = Image.merge("RGBA", (Image.new("L", t.size, 255),)*3 + (t.split()[3],)); dark.paste(inv, (20, 20), inv)
    sheet.paste(dark, (220, 0)); sheet.convert("RGB").save("/tmp/atrace-tray-preview.png")
