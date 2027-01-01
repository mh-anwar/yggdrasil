#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.11"
# dependencies = ["resvg-py==0.2.3", "pillow==12.0.0", "numpy==2.3.5"]
# ///
"""Makes every icon file from the SVGs in this folder: uv run icon/build.py"""
import io
import pathlib

import numpy as np
import resvg_py
from PIL import Image, ImageFilter

ICON = pathlib.Path(__file__).parent
EXTENSION = ICON.parent / "extension" / "src"


def draw(name, size):
    svg = (ICON / f"{name}.svg").read_text()
    png = bytes(resvg_py.svg_to_bytes(svg_string=svg, width=size, height=size))
    return Image.open(io.BytesIO(png)).convert("RGBA")


def noise(random, size, blur):
    spots = Image.fromarray((random.random((size, size)) * 255).astype("uint8"))
    n = np.asarray(spots.filter(ImageFilter.GaussianBlur(blur)), float)
    return (n - n.mean()) / n.std()


def pressed(picture):
    """Paper grain and uneven ink, as from a wooden block. The SVG stays plain and small."""
    random = np.random.default_rng(7)
    size = picture.width
    a = np.asarray(picture, float).copy()
    plain = a[..., :3].copy()
    color = a[..., :3]
    fine, coarse, wide = (noise(random, size, blur) for blur in (1.1, 3.2, 70))
    light = color.mean(2) / 255
    strength = (color.max(2) - color.min(2)) / 255
    # Blocks of colour take the grain most, paper and black ink little.
    grain = 7 + 17 * np.clip(strength * 1.6, 0, 1) * (light < 0.72)
    color += (grain * (0.75 * fine + 0.45 * coarse))[..., None]
    color += (5 * wide * (light > 0.55))[..., None] * np.array([1, 0.95, 0.8])
    # The red door stays calmer than the bark around it.
    red = (plain[..., 0] > 150) & (plain[..., 1] < 100)
    color[red] = color[red] * 0.6 + plain[red] * 0.4
    bare = ~red & (fine * 0.6 + coarse > 1.9) & (light > 0.12) & (light < 0.66)
    color[bare] = color[bare] * 0.55 + np.array([248, 238, 214]) * 0.45
    a[..., :3] = np.clip(color, 0, 255)
    return Image.fromarray(a.astype("uint8"))


PRINT = pressed(draw("yggdrasil", 1024))


def icon(size):
    if size <= 32:
        return draw("yggdrasil-small", size)
    if size <= 64:
        return draw("yggdrasil-medium", size)
    return PRINT.resize((size, size), Image.Resampling.LANCZOS)


for size in (16, 24, 32, 48, 64, 128, 256):
    icon(size).save(ICON / f"yggdrasil-{size}.png", optimize=True)
for size in (16, 32, 48, 128):
    icon(size).save(EXTENSION / f"icon{size}.png", optimize=True)
for size in (16, 32, 48):
    draw("yggdrasil-off", size).save(EXTENSION / f"off{size}.png", optimize=True)
favicon = [icon(size) for size in (16, 32, 48)]
favicon[-1].save(ICON / "favicon.ico", sizes=[i.size for i in favicon], append_images=favicon[:-1])
