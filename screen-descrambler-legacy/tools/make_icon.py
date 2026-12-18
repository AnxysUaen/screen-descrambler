"""Generate assets/icon.ico for screen-descrambler.

Draws a stylised tomato ("小番茄") on a dark purple rounded square.
Run: python tools/make_icon.py
"""
from pathlib import Path

from PIL import Image, ImageDraw, ImageFilter

S = 1024  # supersampled working size
img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
d = ImageDraw.Draw(img)

# rounded square background with a soft vertical gradient
bg = Image.new("RGBA", (S, S), (0, 0, 0, 0))
bd = ImageDraw.Draw(bg)
for y in range(S):
    t = y / (S - 1)
    r = int(79 + (24 - 79) * t)
    g = int(23 + (8 - 23) * t)
    b = int(135 + (62 - 135) * t)
    bd.line([(0, y), (S, y)], fill=(r, g, b, 255))
mask = Image.new("L", (S, S), 0)
ImageDraw.Draw(mask).rounded_rectangle([24, 24, S - 24, S - 24], radius=210, fill=255)
img.paste(bg, (0, 0), mask)
d = ImageDraw.Draw(img)

# subtle inner border
d.rounded_rectangle([24, 24, S - 24, S - 24], radius=210, outline=(255, 255, 255, 46), width=14)

# tomato body
body = [214, 300, S - 214, S - 150]
d.ellipse(body, fill=(235, 54, 120, 255))
d.ellipse([258, 344, S - 258, S - 194], fill=(251, 86, 128, 255))
d.ellipse([300, 392, 520, 600], fill=(255, 151, 170, 70))

# green calyx: star of five leaves around the top
cx, cy = S // 2, 372
leaves = [
    # (angle in degrees, length, half-width)
    (-90, 120, 52),
    (-36, 150, 50),
    (12, 150, 46),
    (58, 130, 44),
    (98, 110, 40),
    (-140, 140, 46),
]
import math

for ang, length, half in leaves:
    a = math.radians(ang)
    tip = (cx + math.cos(a) * length, cy + math.sin(a) * length)
    left = (cx + math.cos(a + math.pi / 2) * half, cy + math.sin(a + math.pi / 2) * half)
    right = (cx + math.cos(a - math.pi / 2) * half, cy + math.sin(a - math.pi / 2) * half)
    d.polygon([left, tip, right], fill=(88, 196, 106, 255))
    d.line([(cx, cy), tip], fill=(44, 140, 70, 255), width=14)

d.ellipse([cx - 44, cy - 44, cx + 44, cy + 44], fill=(44, 140, 70, 255))
# little stem
d.rounded_rectangle([cx - 22, cy - 140, cx + 22, cy - 30], radius=22, fill=(44, 140, 70, 255))

# glossy highlight
gloss = Image.new("RGBA", (S, S), (0, 0, 0, 0))
gd = ImageDraw.Draw(gloss)
gd.ellipse([330, 470, 520, 600], fill=(255, 255, 255, 60))
gloss = gloss.filter(ImageFilter.GaussianBlur(30))
img = Image.alpha_composite(img, gloss)

out = Path(__file__).resolve().parent.parent / "assets"
out.mkdir(parents=True, exist_ok=True)
img.save(out / "icon.png")
img.save(out / "icon.ico", sizes=[(16, 16), (20, 20), (24, 24), (32, 32), (40, 40), (48, 48), (64, 64), (128, 128), (256, 256)])
print("wrote", out / "icon.ico")
