#!/usr/bin/env python3
"""Build the Telegram Desktop emoji set zips 1 ("Android") and 2 ("Twemoji")
from open-source artwork only.

Telegram Desktop 6.2+ (emoji set version 8, Unicode 17) downloads optional
emoji sets from posts 3223 (set 1) and 3224 (set 2) of the @tdhbcfiles
channel, which our server serves from data/cloud-files (see
build_cloud_files.py). Telegram's own zips are never used: this script draws
the sprites itself, the way Telegram's emoji codegen does (lib_ui codegen
"--images" mode, codegen/emoji/generator.cpp), from upstream artwork:

  * set 1 "Android" = Google Noto Color Emoji, googlefonts/noto-emoji at
    NOTO_TAG: 2D/png/128 images (Apache License 2.0); emoji without a PNG
    there (the flags, which only exist as processed bitmaps in the font) are
    taken from the CBDT bitmaps of 2D/fonts/NotoColorEmoji.ttf (SIL OFL 1.1;
    the flag artwork itself is public domain, third_party/region-flags).
    Telegram renders this set from the same font.
  * set 2 "Twemoji" = jdecked/twemoji (maintained Twitter fork) at
    TWEMOJI_TAG: assets/72x72 PNGs (graphics CC-BY 4.0), looked up with the
    same file name rules as the codegen.

An emoji the source does not have is left as a fully transparent cell (the
client has no per-emoji fallback: it draws whatever the cell holds, so the
emoji is invisible in that set); the missing ones are listed in
<out>/emoji-report/set<N>-missing.txt.

Format, as the client checks it (lib_ui/ui/emoji_config.cpp):
  * the zip holds config.json {"id": N, "version": 8} and emoji_1.webp ...
    emoji_K.webp at the top level; other names are skipped on unpacking
    (GoodSetPartName in chat_helpers/emoji_sets_manager.cpp), so the zip also
    carries LICENSE.txt with the attribution;
  * 72x72 px per emoji, 32 per row, 16 rows (512 emoji) per sheet,
    K = ceil(count / 512); every sheet is 2304 px wide and 1152 px high
    except the last one, which has ceil(rest / 32) rows; a sheet of any
    other size makes the client reject the whole set;
  * the emoji order is the codegen's list built from lib_ui/emoji.txt
    (codegen/emoji/data.cpp, data_read.cpp), ported below: every emoji, then
    right after a skin-tone base its 5 tones, after a two-person base its
    25 tone pairs; emoji index i is in sheet i >> 9, row (i >> 5) & 15,
    column i & 31;
  * sheets are lossy WebP with a transparent background, at quality 99 as
    the codegen writes them, or lower (97, 95, ...) when the zip would not
    stay 5% under the client's 10 MB limit (Noto at 99 is ~10.35 MB).

Run it where Pillow (with WebP) and fontTools are installed, e.g.:

  docker run --rm -v "$PWD:/w" -w /w python:3.12-slim sh -c \\
    'pip install -q pillow fonttools && python -I \\
     scripts/cloud-files/build_emoji_sets.py \\
       --emoji-txt <desktop>/Telegram/lib_ui/emoji.txt \\
       --noto-dir <noto-emoji checkout> --twemoji-dir <twemoji checkout> \\
       --out data/cloud-files'

Without --noto-dir / --twemoji-dir the sources are sparse-cloned (git
needed) at the pinned tags into --cache-dir (data/.emoji-cache). The zips go
to <out>/emoji/set1.zip and set2.zip with ATTRIBUTION-emoji-sets.txt next to
them; build_cloud_files.py --no-dictionaries --out <out> then keeps them and
writes posts.json. --reference-dir <desktop>/Telegram/Resources/emoji with
--contact-sheet <png> draws known emoji out of the sheets with the client's
index math next to the built-in set, to check the order by eye.
"""

from __future__ import annotations

import argparse
import io
import json
import re
import subprocess
import sys
import zipfile
from dataclasses import dataclass
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from build_cloud_files import CLIENT_MAX_ZIP, deterministic_zip  # noqa: E402

NOTO_REPO = "https://github.com/googlefonts/noto-emoji"
NOTO_TAG = "v2026-09-24-unicode18_0"
NOTO_PATHS = ["/2D/png/128/", "/2D/fonts/NotoColorEmoji.ttf", "/2D/fonts/LICENSE",
              "/LICENSE", "/third_party/region-flags/LICENSE"]
TWEMOJI_REPO = "https://github.com/jdecked/twemoji"
TWEMOJI_TAG = "v17.0.3"
TWEMOJI_PATHS = ["/assets/72x72/", "/LICENSE", "/LICENSE-GRAPHICS"]

SET_VERSION = 8             # kSetVersion, lib_ui/ui/emoji_config.cpp
SIZE = 72                   # kUniversalSize
PER_ROW = 32                # kImagesPerRow
ROWS_PER_SHEET = 16         # kImageRowsPerSprite
PER_SHEET = PER_ROW * ROWS_PER_SHEET
# kEmojiQuality of codegen/emoji/generator.cpp is 99; lower ones only to keep
# a margin under the client's 10 MB zip limit.
WEBP_QUALITIES = (99, 97, 95, 92, 90)
SAFE_ZIP = CLIENT_MAX_ZIP * 95 // 100
CONFIG_LIMIT = 65536        # ValidateConfig kSizeLimit
ENTRY_LIMIT = 25 * 1024 * 1024

POSTFIX = 0xFE0F
JOINER = 0x200D
COLORS = (0x1F3FB, 0x1F3FC, 0x1F3FD, 0x1F3FE, 0x1F3FF)
COLOR_MASK = COLORS[0]

ATTRIBUTION = {
    1: f"""Emoji set "Android": Noto Color Emoji by Google.
Source: {NOTO_REPO} (tag {NOTO_TAG}).
Images (2D/png/128): Copyright 2013 Google Inc., Apache License, Version 2.0,
https://www.apache.org/licenses/LICENSE-2.0
Flag images taken from 2D/fonts/NotoColorEmoji.ttf: font under the SIL Open
Font License 1.1 (https://openfontlicense.org); the flag artwork itself is
public domain or exempt from copyright (third_party/region-flags/LICENSE).
Resized to 72x72 and packed into sprite sheets for Telegram Desktop.
""",
    2: f"""Emoji set "Twemoji": Twemoji graphics.
Copyright (c) 2014-2021 Twitter, Inc and other contributors;
Copyright (c) 2022-present Jason Sofonia & Justine De Caires (jdecked/twemoji).
Source: {TWEMOJI_REPO} (tag {TWEMOJI_TAG}), assets/72x72.
Graphics licensed under CC-BY 4.0: https://creativecommons.org/licenses/by/4.0/
Packed into sprite sheets for Telegram Desktop (no other changes).
""",
}
NAMES = {1: "Android", 2: "Twemoji"}


# ---------------------------------------------------------------------------
# The emoji list: port of codegen/emoji/data_read.cpp + data.cpp.

def cps(s: str) -> tuple[int, ...]:
    return tuple(ord(c) for c in s)


def bare(seq) -> tuple[int, ...]:
    return tuple(c for c in seq if c != POSTFIX)


def read_file(text: str) -> list:
    """file -> sections -> parts -> lines -> strings, like ReadFile()."""
    text = text.replace("\r\n", "\n")
    sections = []
    for raw_section in re.split(r"-{8}|={8}", text):
        parts = []
        for raw_part in raw_section.split("\n\n"):
            lines = []
            for raw_line in raw_part.split("\n"):
                line = []
                for field in raw_line.split(","):
                    quotes = field.count('"')
                    if quotes not in (0, 2):
                        raise ValueError(f"bad emoji.txt entry: {field!r}")
                    if quotes == 2:
                        value = field[field.index('"') + 1:field.rindex('"')]
                        if value:
                            line.append(value)
                if line:
                    lines.append(line)
            if lines:
                parts.append(lines)
        if parts:
            sections.append(parts)
    return sections


@dataclass
class Emoji:
    id: tuple[int, ...]
    postfixed: bool = False
    variated: bool = False
    colored: bool = False


def emoji_list(text: str) -> list[Emoji]:
    f = read_file(text)
    if len(f) < 3 or len(f[0]) != 8 or len(f[1]) > 8:
        raise ValueError("wrong emoji.txt parts")

    def colored_line(s):
        for part in f[0]:
            for line in part:
                if line[0] == s:
                    return line
        raise ValueError(f"simple colored emoji not found: {s}")

    colored = []
    for line in f[2][0]:
        for s in line:
            row = colored_line(s)
            if len(row) != 6:
                raise ValueError(f"wrong simple colored emoji: {s}")
            colored.append(cps(row[1]))
    double = []
    if len(f[2]) > 1:
        for line in f[2][1]:
            for s in line:
                row = colored_line(s)
                if len(row) != 26:
                    raise ValueError(f"wrong double colored emoji: {s}")
                double.append((cps(row[0]), cps(row[1]), cps(row[2])))

    order = []
    used = 0
    for part in f[0]:
        first = part[0][0]
        replaced = next((p for p in f[1] if p[0][0] == first), None)
        if replaced is not None:
            used += 1
        for line in (replaced or part):
            order += [cps(s) for s in line]
    if used != len(f[1]):
        raise ValueError("unused non-colored section replacement")
    if len(f) > 3:
        order += [cps(s) for part in f[3] for line in part for s in line]

    variated = set()
    for row in colored:
        if row[1] != COLOR_MASK or COLOR_MASK in row[2:] or row[0] == COLOR_MASK:
            raise ValueError("color code should appear only at index 1")
        variated.add(bare(row[:1] + row[2:]))
    doubles = {}
    for original, same, different in double:
        template = (original[0], COLOR_MASK) if len(original) == 1 else same
        if len(different) < 4 or different[1] != COLORS[0] or different[-1] != COLORS[1]:
            raise ValueError("bad data in double-colored emoji")
        doubles[bare(original)] = (template, different)

    items: list[Emoji] = []
    index: dict[tuple[int, ...], int] = {}

    def add_one(key, emoji):
        if key in index:
            was = items[index[key]]
            if was.postfixed != emoji.postfixed or was.id != emoji.id:
                raise ValueError(f"same emoji with different id: {key}")
            return index[key]
        index[key] = len(items)
        items.append(emoji)
        return index[key]

    for seq in order:
        key = bare(seq)
        if not key:
            raise ValueError("empty emoji id")
        to = len(seq)
        postfixed = (to == 2 and seq[-1] == POSTFIX)
        if postfixed:
            to -= 1
        if any(c in COLORS for c in seq[:to]):
            raise ValueError("color code found in a category emoji")
        i = add_one(key, Emoji(seq[:to], postfixed))
        if key in variated:
            items[i].variated = True
            if seq[0] == POSTFIX:
                raise ValueError("bad first symbol in emoji")
            rest = 1
            if seq[rest:to].count(POSTFIX) == 2 and seq[rest] == POSTFIX:
                rest += 1
            for color in COLORS:
                cid = (seq[0], color) + seq[rest:to]
                add_one(bare(cid), Emoji(cid, colored=True))
        elif key in doubles:
            same, different = doubles[key]
            for c1 in COLORS:
                for c2 in COLORS:
                    pattern = same if c1 == c2 else different
                    cid = tuple(c1 if c == COLORS[0] else c2 if c == COLORS[1] else c
                                for c in pattern if c != POSTFIX)
                    add_one(cid, Emoji(cid, pattern[-1] == POSTFIX))
    return items


def sheet_count(count: int) -> int:
    return -(-count // PER_SHEET)


def sheet_rows(count: int, sheet: int) -> int:
    if sheet + 1 < sheet_count(count):
        return ROWS_PER_SHEET
    return -(-(count - sheet * PER_SHEET) // PER_ROW)


def cell(index: int) -> tuple[int, int, int]:
    """(sheet, x, y) of an emoji, as One::sprite() / row() / column()."""
    return index >> 9, (index & 0x1F) * SIZE, ((index >> 5) & 0x0F) * SIZE


# ---------------------------------------------------------------------------
# Artwork lookup.

def noto_source(noto: Path):
    from fontTools.ttLib import TTFont
    from PIL import Image

    png_dir = noto / "2D/png/128"
    font = TTFont(str(noto / "2D/fonts/NotoColorEmoji.ttf"))
    cmap = font.getBestCmap()
    ligatures = {}
    for lookup in font["GSUB"].table.LookupList.Lookup:
        for sub in lookup.SubTable:
            sub = getattr(sub, "ExtSubTable", sub)
            for first, ligs in getattr(sub, "ligatures", {}).items():
                for lig in ligs:
                    ligatures.setdefault((first, *lig.Component), lig.LigGlyph)
    strike = font["CBDT"].strikeData[0]
    stats = {"png": 0, "font": 0}

    def from_font(seq):
        glyphs = [cmap.get(c) for c in seq]
        if None in glyphs:
            return None
        glyph = glyphs[0] if len(glyphs) == 1 else ligatures.get(tuple(glyphs))
        if glyph is None or glyph not in strike:
            return None
        image = Image.open(io.BytesIO(strike[glyph].imageData)).convert("RGBA")
        w, h = image.size
        if w > h:  # 136x128 bitmaps: 128x128 art with 4 px side margins
            image = image.crop(((w - h) // 2, 0, (w - h) // 2 + h, h))
        return image

    def find(emoji: Emoji):
        seq = bare(emoji.id)
        path = png_dir / ("emoji_u" + "_".join(f"{c:04x}" for c in seq) + ".png")
        if path.exists():
            stats["png"] += 1
            return Image.open(path).convert("RGBA")
        image = from_font(seq)
        if image is not None:
            stats["font"] += 1
        return image

    return find, stats


def twemoji_names(emoji: Emoji) -> list[str]:
    """checkNames of PaintSingleFromFile() for ImageType::Twemoji."""
    parts, full = [], []
    for c in emoji.id:
        if c == POSTFIX:
            full.append("fe0f")
            continue
        parts.append(f"{c:x}")
        full.append(f"{c:x}")
    names = ["-".join(parts), "-".join(full), "-".join(parts) + "-fe0f"]
    joined, start = [], 0
    while True:
        sep = parts.index("200d", start) if "200d" in parts[start:] else -1
        if sep < 0:
            joined.append(parts[start:])
        elif sep > start:
            joined.append(parts[start:sep])
        start = sep + 1
        if start <= 0:
            break
    small = [i for i, group in enumerate(joined) if len(group) == 1]
    if small:
        for bits in range(1 << len(small)):
            out, small_index = [], 0
            for i, group in enumerate(joined):
                out += group
                if len(group) == 1:
                    if bits & (1 << small_index):
                        out.append("fe0f")
                    small_index += 1
                if i + 1 < len(joined):
                    out.append("200d")
            names.append("-".join(out))
    return names


def twemoji_source(twemoji: Path):
    from PIL import Image

    folder = twemoji / "assets/72x72"
    files = {p.stem for p in folder.glob("*.png")}
    by_bare = {}
    for stem in files:
        by_bare.setdefault(stem.replace("-fe0f", ""), []).append(stem)
    stats = {"exact": 0, "fe0f-normalized": 0}

    def find(emoji: Emoji):
        name = next((n for n in twemoji_names(emoji) if n in files), None)
        if name is not None:
            stats["exact"] += 1
        else:
            # Same sequence, only with U+FE0F at other places.
            candidates = by_bare.get("-".join(f"{c:x}" for c in bare(emoji.id)), [])
            if len(candidates) != 1:
                return None
            name = candidates[0]
            stats["fe0f-normalized"] += 1
        return Image.open(folder / f"{name}.png").convert("RGBA")

    return find, stats


# ---------------------------------------------------------------------------
# Sheets, zips, checks.

def build_set(set_id: int, items: list[Emoji], find) -> tuple[bytes, list[int]]:
    from PIL import Image

    count = len(items)
    sheets = [Image.new("RGBA", (PER_ROW * SIZE, sheet_rows(count, s) * SIZE), (0, 0, 0, 0))
              for s in range(sheet_count(count))]
    missing = []
    for i, emoji in enumerate(items):
        image = find(emoji)
        if image is None:
            missing.append(i)
            continue
        if image.size != (SIZE, SIZE):
            image = image.resize((SIZE, SIZE), Image.LANCZOS)
        sheet, x, y = cell(i)
        sheets[sheet].paste(image, (x, y))
    config = json.dumps({"id": set_id, "version": SET_VERSION, "name": NAMES[set_id]})
    for quality in WEBP_QUALITIES:
        entries = [("config.json", (config + "\n").encode())]
        for s, sheet in enumerate(sheets):
            buf = io.BytesIO()
            sheet.save(buf, "WEBP", quality=quality, method=6, alpha_quality=100)
            entries.append((f"emoji_{s + 1}.webp", buf.getvalue()))
        entries.append(("LICENSE.txt", ATTRIBUTION[set_id].encode()))
        blob = deterministic_zip(entries)
        print(f"  set {set_id}: WebP quality {quality}: {len(blob):,} bytes", flush=True)
        if len(blob) <= SAFE_ZIP:
            break
    return blob, missing


def good_set_part_name(name: str) -> bool:
    return name == "config.json" or (name.startswith("emoji_") and name.endswith(".webp"))


def verify_zip(blob: bytes, set_id: int, count: int) -> list[str]:
    """Reproduce the client's checks; returns the problems found."""
    from PIL import Image

    problems = []
    if len(blob) > CLIENT_MAX_ZIP:
        problems.append(f"zip is {len(blob):,} bytes, over 10 MB")
    z = zipfile.ZipFile(io.BytesIO(blob))
    files = {}
    for info in z.infolist():
        if info.file_size > ENTRY_LIMIT:
            problems.append(f"{info.filename} is over 25 MB unpacked")
        if good_set_part_name(info.filename):
            if "/" in info.filename or "\\" in info.filename:
                problems.append(f"{info.filename} is not at the top level")
            files[info.filename] = z.read(info)
    config = files.get("config.json", b"")
    if not config or len(config) > CONFIG_LIMIT:
        problems.append("config.json missing or too large")
    else:
        data = json.loads(config)
        if data.get("id") != set_id or data.get("version") != SET_VERSION:
            problems.append(f"config.json is {data}")
    for s in range(sheet_count(count)):
        name = f"emoji_{s + 1}.webp"
        if name not in files:
            problems.append(f"{name} missing")
            continue
        image = Image.open(io.BytesIO(files[name]))
        if image.format != "WEBP":
            problems.append(f"{name} is {image.format}")
        want = (PER_ROW * SIZE, sheet_rows(count, s) * SIZE)
        if image.size != want:
            problems.append(f"{name} is {image.size}, client wants {want}")
    return problems


PROBES = ["😀", "👍🏽", "👨‍👩‍👧", "🇺🇦", "🫨", "🫩", "🫪", "🏳️‍🌈", "🏴󠁧󠁢󠁥󠁮󠁧󠁿", "❤️",
          "☝🏿", "🧑🏻‍❤️‍🧑🏿", "🫱🏻‍🫲🏼", "#️⃣", "©️", "🐦‍🔥"]


def contact_sheet(items, zips: dict[int, bytes], reference: Path | None, target: Path):
    from PIL import Image, ImageDraw, ImageFont

    index = {bare(e.id): i for i, e in enumerate(items)}
    sources = []
    if reference is not None:
        sources.append(("built-in", lambda s: Image.open(reference / f"emoji_{s + 1}.webp")))
    for set_id, blob in sorted(zips.items()):
        z = zipfile.ZipFile(io.BytesIO(blob))
        sources.append((f"set{set_id}", lambda s, z=z: Image.open(io.BytesIO(z.read(f"emoji_{s + 1}.webp")))))
    sheets = {}
    label_w, pad = 330, 8
    out = Image.new("RGBA", (label_w + len(sources) * (SIZE + pad), (len(PROBES) + 1) * (SIZE + pad)),
                    (255, 255, 255, 255))
    draw = ImageDraw.Draw(out)
    try:
        font = ImageFont.load_default(14)
    except TypeError:
        font = ImageFont.load_default()
    for col, (name, _) in enumerate(sources):
        draw.text((label_w + col * (SIZE + pad), 30), name, fill="black", font=font)
    for row, probe in enumerate(PROBES, start=1):
        y = row * (SIZE + pad)
        i = index.get(bare(cps(probe)))
        code = " ".join(f"{c:X}" for c in cps(probe))
        if i is None:
            draw.text((4, y + 28), f"NOT IN LIST {code}", fill="red", font=font)
            continue
        sheet, cx, cy = cell(i)
        draw.text((4, y + 20), f"#{i} sheet {sheet + 1} r{(i >> 5) & 15} c{i & 31}", fill="black", font=font)
        draw.text((4, y + 40), code, fill="black", font=font)
        for col, (name, load) in enumerate(sources):
            key = (name, sheet)
            if key not in sheets:
                sheets[key] = load(sheet).convert("RGBA")
            tile = sheets[key].crop((cx, cy, cx + SIZE, cy + SIZE))
            out.alpha_composite(tile, (label_w + col * (SIZE + pad), y))
    out.save(target)


# ---------------------------------------------------------------------------

def sparse_clone(repo: str, tag: str, paths: list[str], target: Path) -> Path:
    if not (target / ".git").exists():
        target.parent.mkdir(parents=True, exist_ok=True)
        print(f"cloning {repo} {tag} (sparse) into {target}", flush=True)
        subprocess.run(["git", "clone", "-q", "--depth=1", "--branch", tag, "--filter=blob:none",
                        "--sparse", repo, str(target)], check=True)
    subprocess.run(["git", "-C", str(target), "sparse-checkout", "set", "--no-cone", *paths], check=True)
    return target


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--emoji-txt", required=True, help="Telegram/lib_ui/emoji.txt of the desktop client")
    ap.add_argument("--out", required=True, help="seed directory; zips go to <out>/emoji")
    ap.add_argument("--noto-dir", help=f"googlefonts/noto-emoji checkout at {NOTO_TAG}")
    ap.add_argument("--twemoji-dir", help=f"jdecked/twemoji checkout at {TWEMOJI_TAG}")
    ap.add_argument("--cache-dir", default="data/.emoji-cache", help="where to clone them otherwise")
    ap.add_argument("--sets", default="1,2", help="which sets to build")
    ap.add_argument("--reference-dir", help="Telegram/Resources/emoji, for --contact-sheet")
    ap.add_argument("--contact-sheet", help="write a PNG with known emoji pulled out of the sheets")
    args = ap.parse_args()

    items = emoji_list(Path(args.emoji_txt).read_text(encoding="utf-8"))
    count = len(items)
    print(f"{count} emoji, {sheet_count(count)} sheets, last one {sheet_rows(count, sheet_count(count) - 1)} rows",
          flush=True)
    out = Path(args.out) / "emoji"
    report = Path(args.out) / "emoji-report"
    out.mkdir(parents=True, exist_ok=True)
    report.mkdir(parents=True, exist_ok=True)

    cache = Path(args.cache_dir)
    zips, failed = {}, False
    for set_id in (int(s) for s in args.sets.split(",") if s):
        if set_id == 1:
            noto = Path(args.noto_dir) if args.noto_dir else sparse_clone(
                NOTO_REPO, NOTO_TAG, NOTO_PATHS, cache / "noto-emoji")
            find, stats = noto_source(noto)
        elif set_id == 2:
            twemoji = Path(args.twemoji_dir) if args.twemoji_dir else sparse_clone(
                TWEMOJI_REPO, TWEMOJI_TAG, TWEMOJI_PATHS, cache / "twemoji")
            find, stats = twemoji_source(twemoji)
        else:
            sys.exit(f"set {set_id}: only sets 1 (Noto) and 2 (Twemoji) have free artwork")
        blob, missing = build_set(set_id, items, find)
        (out / f"set{set_id}.zip").write_bytes(blob)
        zips[set_id] = blob
        lines = [f"{i}\t{''.join(map(chr, items[i].id))}\t{' '.join(f'U+{c:04X}' for c in items[i].id)}"
                 for i in missing]
        (report / f"set{set_id}-missing.txt").write_text("\n".join(lines) + "\n", encoding="utf-8")
        problems = verify_zip(blob, set_id, count)
        print(f"set {set_id} ({NAMES[set_id]}): {len(blob):,} bytes, {count - len(missing)} drawn "
              f"{stats}, {len(missing)} missing (transparent), checks: {problems or 'ok'}", flush=True)
        failed = failed or bool(problems)
    (out / "ATTRIBUTION-emoji-sets.txt").write_text(
        "\n".join(ATTRIBUTION[s] for s in sorted(ATTRIBUTION)), encoding="utf-8")
    if args.contact_sheet:
        contact_sheet(items, zips, Path(args.reference_dir) if args.reference_dir else None,
                      Path(args.contact_sheet))
        print(f"wrote {args.contact_sheet}", flush=True)
    if failed:
        sys.exit("some set failed the client's checks")


if __name__ == "__main__":
    main()
