#!/usr/bin/env python3
"""Render the Open Graph card for the FleetKite website.

The card is drawn here rather than in the browser so that it is a plain
static file: the site is a static export, so there is no server to render
one at request time.

The mark is the same geometry as wails-app/frontend/src/assets/images/
fleetkite.svg, redrawn with Pillow because Pillow cannot read SVG.
"""

from pathlib import Path

from PIL import Image, ImageDraw, ImageFilter, ImageFont

WIDTH, HEIGHT = 1200, 630

# The brand gradient, from the app icon.
BRAND_START = (66, 104, 240)
BRAND_END = (23, 45, 130)

BACKGROUND_START = (11, 15, 26)
BACKGROUND_END = (18, 24, 40)

# SFNS carries the Latin wordmark; Hiragino Sans GB carries the Chinese line.
LATIN_FONT = "/System/Library/Fonts/SFNS.ttf"
CJK_FONT = "/System/Library/Fonts/Hiragino Sans GB.ttc"


def lerp(a: int, b: int, t: float) -> int:
    return round(a + (b - a) * t)


def vertical_gradient(size, start, end) -> Image.Image:
    width, height = size
    image = Image.new("RGB", size)
    draw = ImageDraw.Draw(image)
    for y in range(height):
        t = y / max(1, height - 1)
        draw.line(
            [(0, y), (width, y)],
            fill=(lerp(start[0], end[0], t), lerp(start[1], end[1], t), lerp(start[2], end[2], t)),
        )
    return image


def diagonal_gradient(size, start, end) -> Image.Image:
    width, height = size
    image = Image.new("RGB", size)
    draw = ImageDraw.Draw(image)
    for y in range(height):
        for x in range(0, width, 4):
            t = (x / max(1, width - 1) + y / max(1, height - 1)) / 2
            color = (lerp(start[0], end[0], t), lerp(start[1], end[1], t), lerp(start[2], end[2], t))
            draw.rectangle([x, y, x + 4, y], fill=color)
    return image


def draw_mark(canvas: Image.Image, origin, size: int) -> None:
    """The kite mark from fleetkite.svg, scaled into a square tile."""
    draw = ImageDraw.Draw(canvas)
    ox, oy = origin
    s = size / 96

    def pt(x: float, y: float):
        return (ox + x * s, oy + y * s)

    # The rounded tile.
    tile = diagonal_gradient((size, size), BRAND_START, BRAND_END).convert("RGBA")
    mask = Image.new("L", (size, size), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, size - 1, size - 1], radius=19 * s, fill=255)
    canvas.paste(tile, origin, mask)

    # The kite: four facets of the same folded shape.
    draw.polygon([pt(67, 21), pt(73, 55), pt(47, 69), pt(23, 44)], fill=(247, 251, 255))
    draw.polygon([pt(67, 21), pt(73, 55), pt(54.3, 51.2)], fill=(183, 240, 255))
    draw.polygon([pt(54.3, 51.2), pt(73, 55), pt(47, 69)], fill=(89, 209, 244))
    draw.polygon([pt(23, 44), pt(54.3, 51.2), pt(47, 69)], fill=(219, 231, 255))

    # The tail.
    draw.line(
        [pt(46.5, 65.5), pt(41, 71), pt(35.5, 74), pt(26, 74)],
        fill=(179, 236, 255),
        width=max(1, round(4.5 * s)),
        joint="curve",
    )


def main() -> None:
    out = Path(__file__).resolve().parent.parent / "public" / "og.png"

    canvas = vertical_gradient((WIDTH, HEIGHT), BACKGROUND_START, BACKGROUND_END).convert("RGBA")

    # A soft brand-coloured wash behind the mark.
    wash = Image.new("RGBA", (WIDTH, HEIGHT), (0, 0, 0, 0))
    ImageDraw.Draw(wash).ellipse([-260, -300, 620, 420], fill=(66, 104, 240, 90))
    canvas = Image.alpha_composite(canvas, wash.filter(ImageFilter.GaussianBlur(110)))

    draw_mark(canvas, (96, 175), 280)

    draw = ImageDraw.Draw(canvas)
    wordmark = ImageFont.truetype(LATIN_FONT, 92)
    tagline = ImageFont.truetype(CJK_FONT, 42)
    small = ImageFont.truetype(LATIN_FONT, 30)

    draw.text((432, 232), "FleetKite", font=wordmark, fill=(247, 251, 255))
    draw.text((436, 350), "SSH 工作台 · 无 Agent 批量运维", font=tagline, fill=(170, 192, 232))
    draw.text((436, 416), "fleetkite.pages.dev", font=small, fill=(122, 147, 192))

    canvas.convert("RGB").save(out, "PNG", optimize=True)
    print(f"wrote {out}")


if __name__ == "__main__":
    main()
