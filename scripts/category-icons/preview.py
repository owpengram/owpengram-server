#!/usr/bin/env python3
"""Render the category icons' .tgs files with rlottie into one preview sheet.

    go run ./cmd/categoryicons -out /tmp/icons
    python scripts/category-icons/preview.py /tmp/icons sheet.png [--size 160]

Needs `pip install rlottie-python pillow`. rlottie is the renderer the
Telegram clients use, so the sheet shows what they will draw: each icon large
on a dark and a light panel, tinted the way a client tints a text-colour
custom emoji, plus a strip at the real ~22 px size.
"""
import argparse
import gzip
import json
import os

from PIL import Image, ImageDraw, ImageFont
from rlottie_python import LottieAnimation

ORDER = [
    "love", "approval", "disapproval", "cheers", "greeting", "laughter",
    "astonishment", "sadness", "anger", "neutral", "doubt", "silly", "premium",
    "busy", "work", "food", "bath", "sleep", "vacation", "sport", "home",
    "people", "animals", "objects", "flags",
]
THEMES = [((33, 33, 33), (170, 170, 170)), ((255, 255, 255), (112, 117, 121))]


def render(path, size):
    with gzip.open(path, "rb") as f:
        data = f.read().decode("utf-8")
    anim = LottieAnimation.from_data(data)
    img = anim.render_pillow_frame(frame_num=0, width=size, height=size)
    return img.convert("RGBA")


def tint(img, color):
    alpha = img.getchannel("A")
    out = Image.new("RGBA", img.size, color + (0,))
    out.putalpha(alpha)
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("dir")
    ap.add_argument("out")
    ap.add_argument("--size", type=int, default=160)
    args = ap.parse_args()
    names = [n for n in ORDER if os.path.exists(os.path.join(args.dir, n + ".tgs"))]
    names += sorted(
        n[:-4] for n in os.listdir(args.dir)
        if n.endswith(".tgs") and n[:-4] not in names
    )
    size, pad, label = args.size, 24, 22
    cols = 7
    rows = (len(names) + cols - 1) // cols
    cell_w, cell_h = size + pad, size + pad + label
    small = 22
    panel_h = rows * cell_h + pad + small * 2 + pad
    sheet = Image.new("RGB", (cols * cell_w + pad, panel_h * len(THEMES)))
    try:
        font = ImageFont.truetype("arial.ttf", 16)
    except OSError:
        font = ImageFont.load_default()
    for t, (bg, fg) in enumerate(THEMES):
        top = t * panel_h
        ImageDraw.Draw(sheet).rectangle([0, top, sheet.width, top + panel_h], fill=bg)
        for i, name in enumerate(names):
            img = tint(render(os.path.join(args.dir, name + ".tgs"), size), fg)
            x = pad + (i % cols) * cell_w
            y = top + pad + (i // cols) * cell_h
            sheet.paste(img, (x, y), img)
            ImageDraw.Draw(sheet).text((x, y + size + 2), name, fill=fg, font=font)
        # Real-size strip, as in the client.
        y = top + pad + rows * cell_h
        for i, name in enumerate(names):
            img = tint(render(os.path.join(args.dir, name + ".tgs"), small), fg)
            sheet.paste(img, (pad + i * (small + 14), y), img)
    sheet.save(args.out)
    print(args.out)


if __name__ == "__main__":
    main()
