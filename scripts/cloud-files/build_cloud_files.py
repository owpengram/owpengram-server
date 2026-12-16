#!/usr/bin/env python3
"""Build the seed of the cloud files channel (@tdhbcfiles).

Telegram Desktop downloads two kinds of optional files from posts of the public
channel @tdhbcfiles, resolved on the account's own server:

  * spellchecker dictionaries: post 2949 is a JSON manifest (message text),
    every entry points at another post ("tdhbcfiles#<post id>") whose document
    is a zip with <qt_name>.dic and <qt_name>.aff (UTF-8, "SET UTF-8") at the
    top level (chat_helpers/spellchecker_common.cpp);
  * emoji sets: posts 3223 (set 1, "Android"), 3224 (set 2, "Twemoji") and
    3225 (set 3, "JoyPixels"), each a zip with config.json and
    emoji_1.webp ... emoji_N.webp at the top level
    (chat_helpers/emoji_sets_manager.cpp, GoodSetPartName).

The server answers that channel from TELESRV_CLOUD_FILES_SEED_DIR
(default data/cloud-files, gitignored): posts.json plus the files it names.
This script writes that directory:

  python scripts/cloud-files/build_cloud_files.py --out data/cloud-files

Dictionaries come from Chromium's hunspell_dictionaries repository (the same
source Telegram uses; each dictionary keeps its own free license, LGPL/GPL/MPL
or permissive, and its README with the license text is put into the zip, where
the client ignores it). The repository is shallow-cloned into --cache-dir
(~370 MB, removed afterwards unless --keep-cache); --hunspell-dir uses an
existing checkout instead.

Emoji sets 1 (Noto) and 2 (Twemoji) are drawn from the upstream open-source
artwork by build_emoji_sets.py, which writes <out>/emoji/set1.zip and
set2.zip (with LICENSE.txt inside for the attribution); this script never
talks to Telegram. Zips already in <out>/emoji are kept, so the sets only
have to be added once. --emoji-dir re-zips unpacked sets instead: folders
set1, set2, set3 with config.json + emoji_*.webp (+ LICENSE.txt), e.g. a
Telegram Desktop tdata/emoji folder. A set's config.json must carry the
client's set version ("version", 8 for the Unicode 17 sets of Telegram
Desktop 6.2+): older sets are rejected by newer clients. Check each set's
license before serving it: Noto (Apache 2.0) and Twemoji (CC-BY 4.0) allow it
with attribution, JoyPixels' free license does not allow redistribution, so
set 3 is left out.

The server reloads the directory at every start; nothing is rewritten while the
zips are byte-identical (this script writes them deterministically).
"""

from __future__ import annotations

import argparse
import io
import json
import re
import shutil
import subprocess
import sys
import zipfile
from pathlib import Path

CHANNEL = "tdhbcfiles"
MANIFEST_POST_ID = 2949
DICTIONARY_FIRST_POST_ID = 4001
CHROMIUM_REPO = "https://chromium.googlesource.com/chromium/deps/hunspell_dictionaries"

# The desktop rejects (does not unpack) a downloaded zip above 10 MB.
CLIENT_MAX_ZIP = 10 * 1024 * 1024

EMOJI_SETS = [
    # (set id, post id, name)
    (1, 3223, "Android"),
    (2, 3224, "Twemoji"),
    (3, 3225, "JoyPixels"),
]

# QLocale::Language / QLocale::Country values of Qt 6: the manifest id scheme
# of the client (spellchecker_locale_ids.h, kManifestIdScheme = 6).
LANG = {
    "Albanian": 9, "Armenian": 17, "Bulgarian": 45, "Catalan": 48,
    "Croatian": 66, "Czech": 67, "Danish": 68, "Dutch": 72, "English": 75,
    "Estonian": 78, "French": 85, "Galician": 90, "German": 94, "Greek": 96,
    "Hebrew": 103, "Hindi": 105, "Hungarian": 107, "Indonesian": 112,
    "Italian": 119, "Korean": 142, "Latvian": 155, "Lithuanian": 160,
    "NorwegianBokmal": 209, "Persian": 228, "Polish": 230, "Portuguese": 231,
    "Romanian": 235, "Russian": 239, "Serbian": 252, "Slovak": 262,
    "Slovenian": 263, "Spanish": 270, "Swedish": 275, "Tajik": 282,
    "Tamil": 283, "Turkish": 298, "Ukrainian": 303, "Vietnamese": 310,
    "Welsh": 316,
}
COUNTRY = {"Australia": 15, "Brazil": 32, "Canada": 41, "Portugal": 188,
           "UnitedKingdom": 246, "UnitedStates": 248}


def lwc(language: int, country: int) -> int:
    # LWC() in spellchecker_common.cpp: the default country is the bare id.
    if country in (COUNTRY["UnitedStates"], COUNTRY["Brazil"]):
        return language
    return language * 1000 + country


# (Chromium file stem, manifest id, Qt locale name = zip entry stem, display
# name). The order fixes the post ids, so only append to it. Same list as
# Telegram's Telegram/build/update_dictionaries.py, except German, which
# Chromium ships as de_DE_neu.
LANGUAGES = [
    ("uk_UA", LANG["Ukrainian"], "uk_UA", "Українська"),
    ("en_US", LANG["English"], "en_US", "English"),
    ("ru_RU", LANG["Russian"], "ru_RU", "Русский"),
    ("de_DE_neu", LANG["German"], "de_DE", "Deutsch"),
    ("fr_FR", LANG["French"], "fr_FR", "Français"),
    ("es_ES", LANG["Spanish"], "es_ES", "Español"),
    ("pl_PL", LANG["Polish"], "pl_PL", "Polski"),
    ("it_IT", LANG["Italian"], "it_IT", "Italiano"),
    ("pt_BR", LANG["Portuguese"], "pt_BR", "Português (Brazil)"),
    ("pt_PT", lwc(LANG["Portuguese"], COUNTRY["Portugal"]), "pt_PT", "Português"),
    ("en_AU", lwc(LANG["English"], COUNTRY["Australia"]), "en_AU", "English (Australia)"),
    ("en_CA", lwc(LANG["English"], COUNTRY["Canada"]), "en_CA", "English (Canada)"),
    ("en_GB", lwc(LANG["English"], COUNTRY["UnitedKingdom"]), "en_GB", "English (United Kingdom)"),
    ("bg_BG", LANG["Bulgarian"], "bg_BG", "Български"),
    ("ca_ES", LANG["Catalan"], "ca_ES", "Català"),
    ("cs_CZ", LANG["Czech"], "cs_CZ", "Čeština"),
    ("cy_GB", LANG["Welsh"], "cy_GB", "Cymraeg"),
    ("da_DK", LANG["Danish"], "da_DK", "Dansk"),
    ("el_GR", LANG["Greek"], "el_GR", "Ελληνικά"),
    ("et_EE", LANG["Estonian"], "et_EE", "Eesti"),
    ("fa_IR", LANG["Persian"], "fa_IR", "فارسی"),
    ("he_IL", LANG["Hebrew"], "he_IL", "עברית"),
    ("hi_IN", LANG["Hindi"], "hi_IN", "हिन्दी"),
    ("hr_HR", LANG["Croatian"], "hr_HR", "Hrvatski"),
    ("hu-HU", LANG["Hungarian"], "hu_HU", "Magyar"),
    ("hy", LANG["Armenian"], "hy_AM", "Հայերեն"),
    ("id_ID", LANG["Indonesian"], "id_ID", "Indonesia"),
    ("ko", LANG["Korean"], "ko_KR", "한국어"),
    ("lt_LT", LANG["Lithuanian"], "lt_LT", "Lietuvių"),
    ("lv_LV", LANG["Latvian"], "lv_LV", "Latviešu"),
    ("nb_NO", LANG["NorwegianBokmal"], "nb_NO", "Norsk"),
    ("nl_NL", LANG["Dutch"], "nl_NL", "Nederlands"),
    ("ro_RO", LANG["Romanian"], "ro_RO", "Română"),
    ("sk_SK", LANG["Slovak"], "sk_SK", "Slovenčina"),
    ("sl_SI", LANG["Slovenian"], "sl_SI", "Slovenščina"),
    ("sq", LANG["Albanian"], "sq_AL", "Shqip"),
    ("sv_SE", LANG["Swedish"], "sv_SE", "Svenska"),
    ("ta_IN", LANG["Tamil"], "ta_IN", "தமிழ்"),
    ("tg_TG", LANG["Tajik"], "tg_TJ", "Тоҷикӣ"),
    ("tr", LANG["Turkish"], "tr_TR", "Türkçe"),
    ("vi_VN", LANG["Vietnamese"], "vi_VN", "Tiếng Việt"),
    ("gl", LANG["Galician"], "gl_ES", "Galego"),
    # The client renames sr_Cyrl_RS.* to its Qt name after unpacking.
    ("sr", LANG["Serbian"], "sr_Cyrl_RS", "Српски"),
]

_CODEC_ALIAS = {
    "windows-1251": "cp1251",
    "windows-1252": "cp1252",
    "microsoft-cp1251": "cp1251",
}

# Fixed entry timestamp: equal input gives a byte-identical zip, so the server
# keeps the same document and does not upload it again.
_ZIP_TIME = (1980, 1, 1, 0, 0, 0)


def deterministic_zip(entries: list[tuple[str, bytes]]) -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
        for name, data in entries:
            info = zipfile.ZipInfo(name, date_time=_ZIP_TIME)
            info.compress_type = zipfile.ZIP_DEFLATED
            info.external_attr = 0o644 << 16
            z.writestr(info, data)
    return buf.getvalue()


def aff_charset(aff: bytes) -> str:
    for raw in aff.splitlines():
        line = raw.strip()
        if line.startswith(b"\xef\xbb\xbf"):
            line = line[3:].strip()
        if line.startswith(b"SET "):
            return line[4:].strip().decode("ascii", errors="replace")
    return "ISO-8859-1"


def to_utf8(dic: bytes, aff: bytes) -> tuple[bytes, bytes]:
    charset = aff_charset(aff)
    if charset.upper().replace("_", "-") in ("UTF-8", "UTF8"):
        return dic, aff
    codec = _CODEC_ALIAS.get(charset.lower(), charset)
    dic_text = dic.decode(codec)
    aff_text = aff.decode(codec)
    pattern = re.compile(r"^SET\s+\S+\s*$", re.MULTILINE)
    if pattern.search(aff_text):
        aff_text = pattern.sub("SET UTF-8", aff_text, count=1)
    else:
        aff_text = "SET UTF-8\n" + aff_text
    return dic_text.encode("utf-8"), aff_text.encode("utf-8")


def hunspell_checkout(args) -> tuple[Path, bool]:
    if args.hunspell_dir:
        return Path(args.hunspell_dir), False
    clone = Path(args.cache_dir) / "hunspell_dictionaries"
    if (clone / ".git").exists():
        subprocess.run(["git", "-C", str(clone), "fetch", "--depth=1", "origin"], check=True)
        subprocess.run(["git", "-C", str(clone), "reset", "--hard", "FETCH_HEAD"], check=True)
    else:
        clone.parent.mkdir(parents=True, exist_ok=True)
        print(f"cloning {CHROMIUM_REPO} (shallow, ~370 MB) into {clone}", flush=True)
        subprocess.run(["git", "clone", "--depth=1", CHROMIUM_REPO, str(clone)], check=True)
    return clone, not args.keep_cache


def build_dictionaries(src: Path, out: Path, only: set[str]) -> tuple[list[dict], list[dict]]:
    folder = out / "dictionaries"
    folder.mkdir(parents=True, exist_ok=True)
    posts, manifest = [], []
    for index, (stem, lang_id, qt_name, display) in enumerate(LANGUAGES):
        post_id = DICTIONARY_FIRST_POST_ID + index
        if only and stem not in only and qt_name not in only:
            continue
        dic_path, aff_path = src / f"{stem}.dic", src / f"{stem}.aff"
        if not dic_path.exists() or not aff_path.exists():
            print(f"  {qt_name}: skipped, {stem}.dic/.aff not in the checkout", flush=True)
            continue
        try:
            dic, aff = to_utf8(dic_path.read_bytes(), aff_path.read_bytes())
        except (LookupError, UnicodeDecodeError) as e:
            print(f"  {qt_name}: skipped, cannot recode: {e}", flush=True)
            continue
        entries = [(f"{qt_name}.dic", dic), (f"{qt_name}.aff", aff)]
        readme = src / f"README_{stem}.txt"
        if readme.exists():
            entries.append((f"README_{qt_name}.txt", readme.read_bytes()))
        blob = deterministic_zip(entries)
        if len(blob) > CLIENT_MAX_ZIP:
            print(f"  {qt_name}: skipped, zip {len(blob):,} bytes is over the client's 10 MB", flush=True)
            continue
        name = f"{qt_name}.zip"
        (folder / name).write_bytes(blob)
        print(f"  {qt_name}: post {post_id}, {len(blob):,} bytes", flush=True)
        posts.append({
            "id": post_id,
            "file": f"dictionaries/{name}",
            # Telegram names the document after the locale, without extension.
            "file_name": qt_name,
            "mime_type": "application/zip",
        })
        manifest.append({
            "id": lang_id,
            "location": f"{CHANNEL}#{post_id}",
            "name": display,
            "size": len(blob),
        })
    return posts, manifest


def zip_emoji_set(set_dir: Path, set_id: int) -> bytes:
    config = json.loads((set_dir / "config.json").read_text(encoding="utf-8"))
    if config.get("id") != set_id:
        raise ValueError(f"config.json id {config.get('id')!r} is not {set_id}")
    if not isinstance(config.get("version"), int):
        raise ValueError("config.json has no integer version")
    sprites = sorted(
        (p for p in set_dir.glob("emoji_*.webp")),
        key=lambda p: int(p.stem.split("_", 1)[1]))
    numbers = [int(p.stem.split("_", 1)[1]) for p in sprites]
    if not numbers or numbers != list(range(1, len(numbers) + 1)):
        raise ValueError("emoji_1.webp ... emoji_N.webp are missing or not contiguous")
    entries = [("config.json", (set_dir / "config.json").read_bytes())]
    entries += [(p.name, p.read_bytes()) for p in sprites]
    if (set_dir / "LICENSE.txt").exists():
        # Not a GoodSetPartName, so the client skips it when unpacking.
        entries.append(("LICENSE.txt", (set_dir / "LICENSE.txt").read_bytes()))
    return deterministic_zip(entries)


def build_emoji(out: Path, emoji_dir: Path | None) -> list[dict]:
    folder = out / "emoji"
    posts = []
    for set_id, post_id, name in EMOJI_SETS:
        target = folder / f"set{set_id}.zip"
        if emoji_dir is not None and (emoji_dir / f"set{set_id}" / "config.json").exists():
            try:
                blob = zip_emoji_set(emoji_dir / f"set{set_id}", set_id)
            except (ValueError, OSError, json.JSONDecodeError) as e:
                print(f"  emoji set {set_id} ({name}): not packed: {e}", flush=True)
            else:
                folder.mkdir(parents=True, exist_ok=True)
                target.write_bytes(blob)
        if not target.exists():
            print(f"  emoji set {set_id} ({name}): no emoji/set{set_id}.zip, post {post_id} left out", flush=True)
            continue
        size = target.stat().st_size
        if size > CLIENT_MAX_ZIP:
            print(f"  emoji set {set_id} ({name}): {size:,} bytes is over the client's 10 MB, left out", flush=True)
            continue
        print(f"  emoji set {set_id} ({name}): post {post_id}, {size:,} bytes", flush=True)
        posts.append({
            "id": post_id,
            "file": f"emoji/set{set_id}.zip",
            "file_name": f"set{set_id}.zip",
            "mime_type": "application/zip",
        })
    return posts


def manifest_text(entries: list[dict]) -> str:
    lines = ['{"version":1,"dictionaries":[']
    for i, e in enumerate(entries):
        lines.append(json.dumps(e, ensure_ascii=False, sort_keys=True)
                     + ("," if i + 1 < len(entries) else ""))
    lines.append("]}")
    return "\n".join(lines)


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--out", required=True, help="seed directory (TELESRV_CLOUD_FILES_SEED_DIR)")
    ap.add_argument("--hunspell-dir", help="existing checkout of Chromium's hunspell_dictionaries")
    ap.add_argument("--cache-dir", default="data/.hunspell-cache", help="where to clone it otherwise (gitignored)")
    ap.add_argument("--keep-cache", action="store_true", help="keep the clone for the next run")
    ap.add_argument("--languages", default="", help="comma-separated stems or Qt names; default all")
    ap.add_argument("--emoji-dir", help="a Telegram Desktop tdata/emoji folder with set1..set3")
    ap.add_argument("--no-dictionaries", action="store_true", help="only (re)build the emoji posts")
    args = ap.parse_args()

    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    posts: list[dict] = []
    dictionaries: list[dict] = []
    if args.no_dictionaries:
        previous = out / "posts.json"
        if previous.exists():
            old = json.loads(previous.read_text(encoding="utf-8"))
            posts += [p for p in old.get("posts", [])
                      if p.get("id") == MANIFEST_POST_ID
                      or str(p.get("file", "")).startswith("dictionaries/")]
    else:
        src, remove = hunspell_checkout(args)
        try:
            print("dictionaries:", flush=True)
            only = {s for s in args.languages.split(",") if s}
            files, dictionaries = build_dictionaries(src, out, only)
        finally:
            if remove:
                shutil.rmtree(src, ignore_errors=True)
        if dictionaries:
            posts.append({"id": MANIFEST_POST_ID, "text": manifest_text(dictionaries)})
        posts += files

    print("emoji sets:", flush=True)
    posts += build_emoji(out, Path(args.emoji_dir) if args.emoji_dir else None)

    posts.sort(key=lambda p: p["id"])
    (out / "posts.json").write_text(
        json.dumps({"posts": posts}, ensure_ascii=False, indent=1) + "\n",
        encoding="utf-8")
    print(f"wrote {out / 'posts.json'}: {len(posts)} posts", flush=True)
    if not posts:
        sys.exit("nothing to serve")


if __name__ == "__main__":
    main()
