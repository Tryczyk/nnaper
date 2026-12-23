#!/usr/bin/env python3
"""Generate MapLibre-compatible SDF glyph PBF ranges (0-255 .. 65280-65535) with fontstack fallback."""

import argparse
import io
import math
import os
import sys
from typing import List, Optional, Tuple

import numpy as np
from fontTools.pens.boundsPen import BoundsPen
from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont
from PIL import Image, ImageDraw, ImageFont
from scipy.ndimage import distance_transform_edt

EM_SIZE = 24
SUPER = 4
RENDER_SIZE = EM_SIZE * SUPER  # 96 px
BORDER = 3
RADIUS = 8.0
CUTOFF = 0.25
BASELINE_Y = 24  # Shared baseline in 24px units (matches MapLibre SHAPING_DEFAULT_OFFSET=-17)
WHITESPACE_CPS = {0x0020, 0x00A0, 0x2000, 0x2002, 0x2003, 0x2009}


def encode_varint(val: int) -> bytes:
    if val < 0:
        val &= 0xFFFFFFFFFFFFFFFF
    out = bytearray()
    while True:
        b = val & 0x7F
        val >>= 7
        if val:
            out.append(b | 0x80)
        else:
            out.append(b)
            break
    return bytes(out)


def encode_svarint(val: int) -> bytes:
    # ZigZag encoding for sint32 (MapLibre parse_glyph_pbf.ts uses pbf.readSVarint)
    zz = ((val << 1) ^ (val >> 31)) & 0xFFFFFFFF
    return encode_varint(zz)


def encode_field_varint(field_num: int, val: int) -> bytes:
    return encode_varint((field_num << 3) | 0) + encode_varint(val)


def encode_field_svarint(field_num: int, val: int) -> bytes:
    return encode_varint((field_num << 3) | 0) + encode_svarint(val)


def encode_field_bytes(field_num: int, data: bytes) -> bytes:
    return encode_varint((field_num << 3) | 2) + encode_varint(len(data)) + data


class LoadedFont:
    def __init__(self, path: str, weight: Optional[float] = None):
        self.path = path
        base_tt = TTFont(path)
        if weight is not None and "fvar" in base_tt:
            inst_tt = instantiateVariableFont(base_tt, {"wght": float(weight)}, inplace=False)
            buf = io.BytesIO()
            inst_tt.save(buf)
            font_bytes = buf.getvalue()
            self.tt = TTFont(io.BytesIO(font_bytes))
            self.pil = ImageFont.truetype(io.BytesIO(font_bytes), RENDER_SIZE)
        else:
            self.tt = base_tt
            self.pil = ImageFont.truetype(path, RENDER_SIZE)
        self.cmap = self.tt.getBestCmap() or {}
        self.gset = self.tt.getGlyphSet()
        self._ink_cache = {}

    def has_glyph(self, cp: int) -> bool:
        gname = self.cmap.get(cp)
        if not gname:
            return False
        if cp in WHITESPACE_CPS:
            return True
        cached = self._ink_cache.get(gname)
        if cached is not None:
            return cached
        pen = BoundsPen(self.gset)
        try:
            self.gset[gname].draw(pen)
            has_ink = pen.bounds is not None
        except Exception:
            has_ink = False
        self._ink_cache[gname] = has_ink
        return has_ink


def render_sdf_glyph(lf: LoadedFont, cp: int) -> Optional[Tuple[int, int, int, int, int, bytes]]:
    ch = chr(cp)
    try:
        adv_px = max(1, int(round(lf.pil.getlength(ch) / SUPER)))
    except Exception:
        adv_px = EM_SIZE // 2

    if cp in WHITESPACE_CPS:
        return (0, 0, 0, -BASELINE_Y, adv_px, b"")

    canvas_w = RENDER_SIZE * 4
    canvas_h = RENDER_SIZE * 4
    pad_x = RENDER_SIZE
    base_y = RENDER_SIZE * 2

    img = Image.new("L", (canvas_w, canvas_h), 0)
    draw = ImageDraw.Draw(img)
    try:
        draw.text((pad_x, base_y), ch, fill=255, font=lf.pil, anchor="ls")
    except Exception:
        return None

    arr = np.asarray(img, dtype=np.uint8)
    mask = arr >= 128
    ys, xs = np.nonzero(mask)
    if len(xs) == 0:
        return (0, 0, 0, -BASELINE_Y, adv_px, b"")

    x0, x1 = int(xs.min()), int(xs.max()) + 1
    y0, y1 = int(ys.min()), int(ys.max()) + 1

    # Snap glyph box to SUPER grid so metrics and SDF bitmap align cleanly
    gx0 = (x0 // SUPER) * SUPER
    gy0 = (y0 // SUPER) * SUPER
    gx1 = int(math.ceil(x1 / SUPER)) * SUPER
    gy1 = int(math.ceil(y1 / SUPER)) * SUPER

    w = max(1, (gx1 - gx0) // SUPER)
    h = max(1, (gy1 - gy0) // SUPER)
    left = int(round((gx0 - pad_x) / SUPER))
    bearing_y = int(round((base_y - gy0) / SUPER))
    top = bearing_y - BASELINE_Y

    # Crop with extra margin for accurate EDT around BORDER
    margin = int((BORDER + RADIUS + 2) * SUPER)
    cx0 = max(0, gx0 - margin)
    cy0 = max(0, gy0 - margin)
    cx1 = min(canvas_w, gx1 + margin)
    cy1 = min(canvas_h, gy1 + margin)

    sub_mask = mask[cy0:cy1, cx0:cx1]
    dist_out = distance_transform_edt(~sub_mask)
    dist_in = distance_transform_edt(sub_mask)
    # Signed distance in 24px units: negative inside ink, positive outside ink
    signed_dist = (dist_out - dist_in) / float(SUPER)

    out_w = w + 2 * BORDER
    out_h = h + 2 * BORDER
    sample_x = (gx0 - BORDER * SUPER - cx0) + (np.arange(out_w) * SUPER + SUPER // 2)
    sample_y = (gy0 - BORDER * SUPER - cy0) + (np.arange(out_h) * SUPER + SUPER // 2)
    sample_x = np.clip(sample_x, 0, signed_dist.shape[1] - 1)
    sample_y = np.clip(sample_y, 0, signed_dist.shape[0] - 1)

    sampled = signed_dist[np.ix_(sample_y, sample_x)]
    sdf = np.clip(np.rint(255.0 * (1.0 - CUTOFF - sampled / RADIUS)), 0, 255).astype(np.uint8)
    return (w, h, left, top, adv_px, sdf.tobytes())


def encode_glyph_pbf(
    stack_name: str,
    range_start: int,
    range_end: int,
    fonts: List[LoadedFont],
) -> Tuple[bytes, int]:
    glyph_msgs = bytearray()
    count = 0
    for cp in range(range_start, range_end + 1):
        chosen: Optional[LoadedFont] = None
        for lf in fonts:
            if lf.has_glyph(cp):
                chosen = lf
                break
        if chosen is None:
            continue
        rendered = render_sdf_glyph(chosen, cp)
        if rendered is None:
            continue
        w, h, left, top, adv, bmp = rendered
        gbuf = bytearray()
        gbuf += encode_field_varint(1, cp)
        if w > 0 and h > 0 and len(bmp) == (w + 2 * BORDER) * (h + 2 * BORDER):
            gbuf += encode_field_bytes(2, bmp)
        gbuf += encode_field_varint(3, w)
        gbuf += encode_field_varint(4, h)
        gbuf += encode_field_svarint(5, left)
        gbuf += encode_field_svarint(6, top)
        gbuf += encode_field_varint(7, adv)
        glyph_msgs += encode_field_bytes(3, bytes(gbuf))
        count += 1

    stack_buf = bytearray()
    stack_buf += encode_field_bytes(1, stack_name.encode("utf-8"))
    stack_buf += encode_field_bytes(2, f"{range_start}-{range_end}".encode("utf-8"))
    stack_buf += glyph_msgs

    root_buf = encode_field_bytes(1, bytes(stack_buf))
    return root_buf, count


def main() -> int:
    parser = argparse.ArgumentParser(description="Generate MapLibre SDF glyph PBFs with fallback.")
    parser.add_argument("--out", required=True, help="Output root directory (e.g. glyphs)")
    parser.add_argument("--name", required=True, help="Exact fontstack folder name (e.g. 'Overpass Bold')")
    parser.add_argument("--weight", type=float, default=None, help="Optional variable font wght axis (e.g. 400, 600, 700)")
    parser.add_argument("fonts", nargs="+", help="Font files in priority order")
    args = parser.parse_args()

    loaded = [LoadedFont(p, weight=args.weight) for p in args.fonts]
    stack_dir = os.path.join(args.out, args.name)
    os.makedirs(stack_dir, exist_ok=True)

    total_glyphs = 0
    for r in range(256):
        start = r * 256
        end = start + 255
        pbf_bytes, cnt = encode_glyph_pbf(args.name, start, end, loaded)
        total_glyphs += cnt
        out_path = os.path.join(stack_dir, f"{start}-{end}.pbf")
        with open(out_path, "wb") as f:
            f.write(pbf_bytes)

    print(f"Wygenerowano 256 zakresów PBF dla '{args.name}' ({total_glyphs} glifów) -> {stack_dir}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
