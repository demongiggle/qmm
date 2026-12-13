#!/usr/bin/env python3
"""Render tmux `capture-pane -e` snapshots to an optimized GIF.

record-demo.sh writes one text snapshot (SGR escapes only) per capture tick.
This script parses each snapshot into a cell grid, draws it with DejaVu Sans
Mono, drops consecutive duplicates, and encodes with ffmpeg's palette passes.

Usage: render-demo.py FRAMES_DIR OUTPUT.gif [--fps N]
"""

import argparse
import hashlib
import re
import shutil
import subprocess
import sys
import tempfile
import unicodedata
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

CELL_W, CELL_H = 8, 16
FONT_SIZE = 13
DEFAULT_FG = (222, 224, 232)
DEFAULT_BG = (38, 40, 52)

ANSI16 = [
    (0, 0, 0), (205, 0, 0), (0, 205, 0), (205, 205, 0),
    (0, 0, 238), (205, 0, 205), (0, 205, 205), (229, 229, 229),
    (127, 127, 127), (255, 0, 0), (0, 255, 0), (255, 255, 0),
    (92, 92, 255), (255, 0, 255), (0, 255, 255), (255, 255, 255),
]

SGR_RE = re.compile(r"\x1b\[([0-9;]*)m")
OTHER_ESC_RE = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*(\x07|\x1b\\)|\x1b[()][0-9A-B]|\x1b.")


def char_width(ch):
    if unicodedata.combining(ch) or unicodedata.category(ch) in ("Mn", "Me", "Cf"):
        return 0
    return 2 if unicodedata.east_asian_width(ch) in ("W", "F") else 1


def xterm256(n):
    if n < 16:
        return ANSI16[n]
    if n < 232:
        n -= 16
        levels = [0, 95, 135, 175, 215, 255]
        return (levels[n // 36], levels[(n // 6) % 6], levels[n % 6])
    v = 8 + 10 * (n - 232)
    return (v, v, v)


def find_font(bold=False):
    names = ["DejaVuSansMono-Bold.ttf"] if bold else ["DejaVuSansMono.ttf"]
    for base in ("/usr/share/fonts/truetype/dejavu", "/usr/share/fonts"):
        for path in Path(base).rglob(names[0]):
            return str(path)
    return None


class Style:
    __slots__ = ("fg", "bg", "bold", "dim", "underline", "reverse")

    def __init__(self):
        self.fg = self.bg = None
        self.bold = self.dim = self.underline = self.reverse = False

    def copy(self):
        s = Style()
        s.fg, s.bg = self.fg, self.bg
        s.bold, s.dim = self.bold, self.dim
        s.underline, s.reverse = self.underline, self.reverse
        return s

    def colors(self):
        fg = self.fg if self.fg is not None else DEFAULT_FG
        bg = self.bg if self.bg is not None else DEFAULT_BG
        if self.dim:
            fg = tuple(int(c * 0.55) for c in fg)
        if self.reverse:
            fg, bg = bg, fg
        return fg, bg


def apply_sgr(style, params):
    if not params:
        params = [0]
    i = 0
    while i < len(params):
        p = params[i]
        if p == 0:
            style = Style()
        elif p == 1:
            style.bold = True
        elif p == 2:
            style.dim = True
        elif p == 4:
            style.underline = True
        elif p == 7:
            style.reverse = True
        elif p == 22:
            style.bold = style.dim = False
        elif p == 24:
            style.underline = False
        elif p == 27:
            style.reverse = False
        elif p == 39:
            style.fg = None
        elif p == 49:
            style.bg = None
        elif 30 <= p <= 37:
            style.fg = ANSI16[p - 30]
        elif 40 <= p <= 47:
            style.bg = ANSI16[p - 40]
        elif 90 <= p <= 97:
            style.fg = ANSI16[p - 90 + 8]
        elif 100 <= p <= 107:
            style.bg = ANSI16[p - 100 + 8]
        elif p in (38, 48):
            target = "fg" if p == 38 else "bg"
            if i + 1 < len(params) and params[i + 1] == 5 and i + 2 < len(params):
                setattr(style, target, xterm256(params[i + 2]))
                i += 2
            elif i + 1 < len(params) and params[i + 1] == 2 and i + 4 < len(params):
                setattr(style, target, tuple(params[i + 2:i + 5]))
                i += 4
        i += 1
    return style


def parse_snapshot(text, cols, rows):
    """Return a rows x cols grid of (char, style) cells."""
    grid = []
    lines = text.split("\n")
    for y in range(rows):
        line = lines[y] if y < len(lines) else ""
        cells = []
        style = Style()
        pos = 0
        while pos < len(line):
            m = SGR_RE.match(line, pos)
            if m:
                params = [int(p) if p else 0 for p in m.group(1).split(";")] if m.group(1) else [0]
                style = apply_sgr(style, params)
                pos = m.end()
                continue
            m = OTHER_ESC_RE.match(line, pos)
            if m:
                pos = m.end()
                continue
            ch = line[pos]
            pos += 1
            if unicodedata.combining(ch):
                if cells:
                    prev_ch, prev_style = cells[-1]
                    cells[-1] = (prev_ch + ch, prev_style)
                continue
            width = char_width(ch)
            if width == 0:
                continue
            cells.append((ch, style.copy()))
            for _ in range(width - 1):
                cells.append(("", style.copy()))
            if len(cells) >= cols:
                cells = cells[:cols]
                break
        cells.extend([(" ", Style())] * (cols - len(cells)))
        grid.append(cells[:cols])
    return grid


def render_grid(grid, cols, rows, font, bold_font):
    img = Image.new("RGB", (cols * CELL_W, rows * CELL_H), DEFAULT_BG)
    draw = ImageDraw.Draw(img)
    for y, row in enumerate(grid):
        for x, (ch, style) in enumerate(row):
            fg, bg = style.colors()
            if bg != DEFAULT_BG:
                draw.rectangle([x * CELL_W, y * CELL_H, (x + 1) * CELL_W - 1, (y + 1) * CELL_H - 1], fill=bg)
            if ch and ch != " ":
                draw.text((x * CELL_W, y * CELL_H + 1), ch,
                          font=bold_font if style.bold else font, fill=fg)
            if style.underline:
                draw.line([(x * CELL_W, y * CELL_H + 14), ((x + 1) * CELL_W - 1, y * CELL_H + 14)], fill=fg)
    return img


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("frames_dir")
    ap.add_argument("output")
    ap.add_argument("--fps", type=int, default=5)
    args = ap.parse_args()

    frames = sorted(Path(args.frames_dir).glob("*.txt"))
    if not frames:
        sys.exit(f"no snapshots in {args.frames_dir}")
    for tool in ("ffmpeg",):
        if shutil.which(tool) is None:
            sys.exit(f"{tool} not found on PATH")
    font_path, bold_path = find_font(), find_font(bold=True)
    if not font_path:
        sys.exit("DejaVu Sans Mono not found under /usr/share/fonts")
    font = ImageFont.truetype(font_path, FONT_SIZE)
    bold_font = ImageFont.truetype(bold_path or font_path, FONT_SIZE)

    texts = [f.read_text(encoding="utf-8", errors="replace") for f in frames]
    cols = rows = 0
    for text in texts:
        lines = text.split("\n")
        if lines and lines[-1] == "":
            lines.pop()  # artifact of the trailing newline
        rows = max(rows, len(lines))
        for line in lines:
            plain = OTHER_ESC_RE.sub("", SGR_RE.sub("", line))
            w = sum(char_width(c) for c in plain)
            cols = max(cols, w)

    tmp = Path(tempfile.mkdtemp(prefix="qmm-demo-render-"))
    written, last_hash = 0, None
    for text in texts:
        if written == 0 and not OTHER_ESC_RE.sub("", SGR_RE.sub("", text)).strip():
            continue  # leading blank frames captured before the client paints
        digest = hashlib.sha256(text.encode()).digest()
        if digest == last_hash:
            continue
        last_hash = digest
        grid = parse_snapshot(text, cols, rows)
        render_grid(grid, cols, rows, font, bold_font).save(tmp / f"{written:04d}.png")
        written += 1
    if written == 0:
        sys.exit("no frames rendered")

    palette = tmp / "palette.png"
    subprocess.run(
        ["ffmpeg", "-y", "-v", "error", "-framerate", str(args.fps),
         "-i", str(tmp / "%04d.png"),
         "-vf", "palettegen=stats_mode=diff:max_colors=256", str(palette)],
        check=True)
    subprocess.run(
        ["ffmpeg", "-y", "-v", "error", "-framerate", str(args.fps),
         "-i", str(tmp / "%04d.png"), "-i", str(palette),
         "-lavfi", "[0:v][1:v] paletteuse=dither=bayer:bayer_scale=4:diff_mode=rectangle",
         "-r", str(args.fps), args.output],
        check=True)
    print(f"{written} frames at {args.fps}fps "
          f"({written / args.fps:.1f}s), {cols}x{rows} cells -> {args.output}")
    shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    main()
