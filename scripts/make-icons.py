#!/usr/bin/env python3
"""Makes the app icons from build/icon/*.svg. Needs rsvg-convert (librsvg).

  python3 scripts/make-icons.py

build/appicon.png      macOS (and what Wails makes the .icns from): the icon
                       inside Apple's margin, with rounded corners
frontend/src/assets/logo.svg  the logo in the header
build/windows/icon.ico full size; 32 px and below use the simpler drawing
"""
import re
import struct
import subprocess
from pathlib import Path

BUILD = Path(__file__).resolve().parent.parent / "build"


def artwork(name):
    svg = (BUILD / "icon" / name).read_text()
    return re.sub(r"^<svg[^>]*>|</svg>\s*$", "", svg)


def rounded(name, inset, radius):
    size = 1024 - 2 * inset
    return (
        '<svg xmlns="http://www.w3.org/2000/svg" width="1024" height="1024">'
        f'<clipPath id="shape"><rect x="{inset}" y="{inset}" width="{size}" height="{size}" rx="{radius}"/></clipPath>'
        f'<g clip-path="url(#shape)"><g transform="translate({inset} {inset}) scale({size / 1024})">{artwork(name)}</g></g></svg>'
    )


def png(svg, pixels):
    return subprocess.run(
        ["rsvg-convert", "-w", str(pixels), "-h", str(pixels)],
        input=svg.encode(), capture_output=True, check=True,
    ).stdout


# The logo in the app's header.
(BUILD.parent / "frontend" / "src" / "assets").mkdir(exist_ok=True)
(BUILD.parent / "frontend" / "src" / "assets" / "logo.svg").write_text(rounded("icon.svg", 0, 232) + "\n")

(BUILD / "appicon.png").write_bytes(png(rounded("icon.svg", 100, 186), 1024))

sizes = [16, 24, 32, 48, 64, 128, 256]
images = [png(rounded("icon-small.svg" if s <= 32 else "icon.svg", 0, 184), s) for s in sizes]
offset = 6 + 16 * len(sizes)
header, body = struct.pack("<HHH", 0, 1, len(sizes)), b""
for size, image in zip(sizes, images):
    header += struct.pack("<BBBBHHII", size % 256, size % 256, 0, 0, 1, 32, len(image), offset + len(body))
    body += image
(BUILD / "windows" / "icon.ico").write_bytes(header + body)
