#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.11"
# dependencies = ["resvg-py==0.2.3", "pillow==12.0.0"]
# ///
"""Makes every icon file from the SVGs in this folder: uv run icon/build.py"""
import io
import pathlib

import resvg_py
from PIL import Image

ICON = pathlib.Path(__file__).parent
EXTENSION = ICON.parent / "extension" / "src"


def draw(name, size):
    svg = (ICON / f"{name}.svg").read_text()
    png = bytes(resvg_py.svg_to_bytes(svg_string=svg, width=size, height=size))
    return Image.open(io.BytesIO(png)).convert("RGBA")


def source(size):
    return "yggdrasil-small" if size <= 32 else "yggdrasil"


for size in (16, 24, 32, 48, 64, 128, 256):
    draw(source(size), size).save(ICON / f"yggdrasil-{size}.png", optimize=True)
for size in (16, 32, 48, 128):
    draw(source(size), size).save(EXTENSION / f"icon{size}.png", optimize=True)
for size in (16, 32, 48):
    draw("yggdrasil-off", size).save(EXTENSION / f"off{size}.png", optimize=True)
favicon = [draw(source(size), size) for size in (16, 32, 48)]
favicon[-1].save(ICON / "favicon.ico", sizes=[i.size for i in favicon], append_images=favicon[:-1])
