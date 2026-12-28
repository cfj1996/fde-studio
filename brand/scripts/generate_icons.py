#!/usr/bin/env python3
"""Generate crisp anti-aliased raster app icons & PWA icons from FDE Studio VI spec."""

from __future__ import annotations

import shutil
import subprocess
import tempfile
from pathlib import Path
from typing import Tuple

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[2]
BRAND_SVG = ROOT / "brand" / "svg"

RGB = Tuple[int, int, int]
RGBA = Tuple[int, int, int, int]


def hex_to_rgb(h: str) -> RGB:
    h = h.lstrip("#")
    return (int(h[0:2], 16), int(h[2:4], 16), int(h[4:6], 16))


def lerp_color(c1: RGB, c2: RGB, t: float) -> RGB:
    t = max(0.0, min(1.0, t))
    return (
        round(c1[0] + (c2[0] - c1[0]) * t),
        round(c1[1] + (c2[1] - c1[1]) * t),
        round(c1[2] + (c2[2] - c1[2]) * t),
    )


def render_gradient_bg(size: int, stops: list[tuple[float, str]]) -> Image.Image:
    """Render diagonal linear gradient matching the SVG mark."""
    img = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    px = img.load()
    parsed = [(pos, hex_to_rgb(col)) for pos, col in stops]
    denom = max(1, 2 * (size - 1))
    for y in range(size):
        for x in range(size):
            t = (x + y) / denom
            color = parsed[-1][1]
            for i in range(len(parsed) - 1):
                p0, c0 = parsed[i]
                p1, c1 = parsed[i + 1]
                if t <= p1:
                    local_t = (t - p0) / max(1e-6, p1 - p0)
                    color = lerp_color(c0, c1, local_t)
                    break
            px[x, y] = (*color, 255)
    return img


def render_mark(
    size: int,
    stops: list[tuple[float, str]],
    spine_color: str,
    bar_color: str,
    dot_color: str,
    rim_color: RGBA = (255, 255, 255, 72),
    full_bleed: bool = False,
) -> Image.Image:
    """Render the FDE Modular F-Bridge mark at exact pixel size with 4x supersampling."""
    ss = 4 if size <= 256 else 2
    s = size * ss
    scale = s / 64.0

    canvas = Image.new("RGBA", (s, s), (0, 0, 0, 0))
    grad = render_gradient_bg(s, stops)

    mask = Image.new("L", (s, s), 0)
    mdraw = ImageDraw.Draw(mask)
    if full_bleed:
        mdraw.rectangle([0, 0, s, s], fill=255)
    else:
        pad = 2 * scale
        rx = 14 * scale
        mdraw.rounded_rectangle([pad, pad, s - pad, s - pad], radius=rx, fill=255)

    canvas.paste(grad, (0, 0), mask)
    draw = ImageDraw.Draw(canvas)

    if not full_bleed:
        overlay = Image.new("RGBA", (s, s), (0, 0, 0, 0))
        odraw = ImageDraw.Draw(overlay)
        pad = 2.75 * scale
        rx = 13.25 * scale
        odraw.rounded_rectangle(
            [pad, pad, s - pad, s - pad],
            radius=rx,
            outline=rim_color,
            width=max(1, round(1.5 * scale)),
        )
        canvas = Image.alpha_composite(canvas, overlay)
        draw = ImageDraw.Draw(canvas)

    # Vertical spine + top bar (clean rounded F-frame)
    sc = (*hex_to_rgb(spine_color), 255)
    draw.rounded_rectangle(
        [17 * scale, 15 * scale, 47 * scale, 24 * scale],
        radius=4.5 * scale,
        fill=sc,
    )
    draw.rounded_rectangle(
        [17 * scale, 15 * scale, 26 * scale, 49 * scale],
        radius=4.5 * scale,
        fill=sc,
    )

    # Middle guardrail beam (precision gap from spine)
    bc = (*hex_to_rgb(bar_color), 255)
    draw.rounded_rectangle(
        [29.5 * scale, 29 * scale, 45 * scale, 37 * scale],
        radius=4 * scale,
        fill=bc,
    )

    # Lower-right AI node
    dc = (*hex_to_rgb(dot_color), 255)
    cx, cy, r = 42.5 * scale, 44.5 * scale, 4.5 * scale
    draw.ellipse([cx - r, cy - r, cx + r, cy + r], fill=dc)

    return canvas.resize((size, size), Image.Resampling.LANCZOS)


def generate_studio_tauri_icons() -> None:
    out = ROOT / "studio" / "src-tauri" / "icons"
    out.mkdir(parents=True, exist_ok=True)
    stops = [(0.0, "#1E40AF"), (0.52, "#2563EB"), (1.0, "#06B6D4")]

    icon_512 = render_mark(512, stops, "#FFFFFF", "#67E8F9", "#A5F3FC")
    icon_512.save(out / "icon.png")
    render_mark(32, stops, "#FFFFFF", "#67E8F9", "#A5F3FC").save(out / "32x32.png")
    render_mark(128, stops, "#FFFFFF", "#67E8F9", "#A5F3FC").save(out / "128x128.png")
    render_mark(256, stops, "#FFFFFF", "#67E8F9", "#A5F3FC").save(out / "128x128@2x.png")

    # Windows multi-size .ico
    icon_256 = render_mark(256, stops, "#FFFFFF", "#67E8F9", "#A5F3FC")
    icon_256.save(
        out / "icon.ico",
        format="ICO",
        sizes=[(16, 16), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)],
    )

    # macOS .icns via iconutil (if available)
    if shutil.which("iconutil"):
        with tempfile.TemporaryDirectory() as tmp:
            iconset = Path(tmp) / "icon.iconset"
            iconset.mkdir()
            for sz in (16, 32, 128, 256, 512):
                render_mark(sz, stops, "#FFFFFF", "#67E8F9", "#A5F3FC").save(
                    iconset / f"icon_{sz}x{sz}.png"
                )
                render_mark(sz * 2, stops, "#FFFFFF", "#67E8F9", "#A5F3FC").save(
                    iconset / f"icon_{sz}x{sz}@2x.png"
                )
            subprocess.run(
                ["iconutil", "-c", "icns", str(iconset), "-o", str(out / "icon.icns")],
                check=True,
            )


def generate_pwa_and_favicons() -> None:
    # Assistant PWA PNG icons
    aw_pub = ROOT / "agent-web" / "web" / "public"
    aw_pub.mkdir(parents=True, exist_ok=True)
    aw_stops = [(0.0, "#1E40AF"), (0.60, "#1D4ED8"), (1.0, "#0284C7")]
    render_mark(192, aw_stops, "#FFFFFF", "#6EE7B7", "#34D399").save(aw_pub / "icon-192.png")
    render_mark(512, aw_stops, "#FFFFFF", "#6EE7B7", "#34D399").save(aw_pub / "icon-512.png")
    render_mark(
        180, aw_stops, "#FFFFFF", "#6EE7B7", "#34D399", full_bleed=True
    ).save(aw_pub / "apple-touch-icon.png")

    # Copy canonical SVG favicons into each web app's public/ directory
    mapping = {
        "fde-studio-mark.svg": ROOT / "studio" / "public" / "icon.svg",
        "fde-hub-mark.svg": ROOT / "admin-console" / "public" / "icon.svg",
        "fde-assistant-mark.svg": ROOT / "agent-web" / "web" / "public" / "icon.svg",
        "fde-ops-mark.svg": ROOT / "platform-ops" / "web" / "public" / "icon.svg",
        "fde-workspace-mark.svg": ROOT / "ui" / "public" / "icon.svg",
    }
    for src_name, dst in mapping.items():
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(BRAND_SVG / src_name, dst)


if __name__ == "__main__":
    generate_studio_tauri_icons()
    generate_pwa_and_favicons()
    print("Generated all FDE Studio VI icons successfully.")
