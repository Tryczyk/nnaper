#!/usr/bin/env python3
"""Verify glyph coverage (Polish diacritics, Q/q/X/x, digits, punctuation) of a font file."""

import sys
from fontTools.ttLib import TTFont
from fontTools.pens.boundsPen import BoundsPen

GROUPS = [
    ("Polskie diakrytyki (18)", "ąćęłńóśźżĄĆĘŁŃÓŚŹŻ"),
    ("Litery Q/q/X/x/V/v", "QqXxVv"),
    ("Alfabet ASCII (wielkie)", "ABCDEFGHIJKLMNOPQRSTUVWXYZ"),
    ("Alfabet ASCII (małe)", "abcdefghijklmnopqrstuvwxyz"),
    ("Cyfry", "0123456789"),
    ("Znaki drogowe i interpunkcja", "-().,!/:;+#&@%_"),
]


def inspect_font(path: str) -> int:
    tt = TTFont(path)
    cmap = tt.getBestCmap() or {}
    gset = tt.getGlyphSet()

    print(f"=== Weryfikacja czcionki: {path} ===")
    print(f"Liczba glifów: {len(tt.getGlyphOrder())}, wpisów cmap: {len(cmap)}")

    for rec in tt["name"].names:
        if rec.nameID in (1, 2, 4, 6):
            try:
                print(f"  nameID={rec.nameID}: {rec.toUnicode()}")
            except Exception:
                pass

    total_missing = 0
    for label, chars in GROUPS:
        present = []
        missing = []
        for ch in chars:
            gname = cmap.get(ord(ch))
            if not gname:
                missing.append(f"{ch}(brak)")
                continue
            pen = BoundsPen(gset)
            gset[gname].draw(pen)
            if pen.bounds is None:
                missing.append(f"{ch}(pusty:{gname})")
            else:
                present.append(ch)
        total_missing += len(missing)
        print(f"[{label}] {len(present)}/{len(chars)} obecne: {''.join(present)}")
        if missing:
            print(f"  -> braki (uzupełni fallback): {', '.join(missing)}")

    return 0 if total_missing == 0 else 1


if __name__ == "__main__":
    if len(sys.argv) < 2:
        print("Użycie: python scripts/fonts/test_glify.py <sciezka_do_czcionki.otf|.ttf>")
        sys.exit(2)
    sys.exit(inspect_font(sys.argv[1]))
