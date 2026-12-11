#!/usr/bin/env python3
"""Export the Inter glyph outlines the charts need to inter.json.

Run only when the glyph set or the weights change (needs fonttools, uharfbuzz):
    python3 -I export_inter.py /path/to/InterVariable.ttf inter.json
Inter is licensed under the SIL Open Font License (see INTER-LICENSE.txt).
"""
import io
import json
import sys

import uharfbuzz as hb
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.ttLib import TTFont
from fontTools.varLib import instancer

CHARS = "".join(chr(c) for c in range(32, 127)) + "×·–—’…"
FACES = {"regular": (400, 14), "bold": (600, 14), "title": (600, 20)}
FEATURES = {"kern": True, "liga": False, "calt": False, "clig": False}


def export(path, wght, opsz):
    font = instancer.instantiateVariableFont(TTFont(path), {"wght": wght, "opsz": opsz})
    buf = io.BytesIO()
    font.save(buf)
    font = TTFont(io.BytesIO(buf.getvalue()))
    shaper = hb.Font(hb.Face(buf.getvalue()))
    glyphset, cmap, metrics = font.getGlyphSet(), font.getBestCmap(), font["hmtx"]

    glyphs = {}
    for ch in CHARS:
        name = cmap[ord(ch)]
        pen = SVGPathPen(glyphset, ntos=lambda v: str(round(v)))
        glyphset[name].draw(pen)
        glyphs[ch] = {"a": metrics[name][0], "d": pen.getCommands()}

    kern = {}
    for left in CHARS:
        for right in CHARS:
            run = hb.Buffer()
            run.add_str(left + right)
            run.guess_segment_properties()
            hb.shape(shaper, run, FEATURES)
            delta = run.glyph_positions[0].x_advance - glyphs[left]["a"]
            if delta:
                kern[left + right] = delta
    return {"upm": font["head"].unitsPerEm, "glyphs": glyphs, "kern": kern}


def main():
    source, out = sys.argv[1], sys.argv[2]
    data = {name: export(source, *loc) for name, loc in FACES.items()}
    with open(out, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
        f.write("\n")


if __name__ == "__main__":
    main()
