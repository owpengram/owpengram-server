# GIF packs

The GIF picker's catalog (what the built-in `@gif` inline bot serves, the
trending strip and the category icons Love, Approval, ... Silly) comes from
**GIF packs**: a `pack.json` manifest plus the MP4 files it lists. Every GIF
names its category in the pack -- nothing is guessed from titles. The admin
panel can still add single GIFs and edit those by hand; a pack GIF can only
be enabled or disabled there (its title, category and order come from the
pack, see below).

The project's own pack lives in the `owpengram-gifpacks` repository and is
shipped as a release asset (`owpengram-gifs-v<N>.zip`).

## Installing a pack

**From the admin panel:** GIFs → **Upload pack**. Choose or drop the `.zip`
(up to 512 MB). The server stores it aside, checks every GIF (checksum, MP4
container, the 50 MB limit) and dry-runs the import: the window shows the
pack, its version, what the import would do (new files, reused, adopted,
removed, legacy removed) and a preview of its GIFs by category. Nothing
changes until you confirm. Confirming moves the archive into the packs
folder as `<pack_id>-v<version>.zip` -- so every later start keeps seeing it
-- imports it, and deletes older archives of the same pack from the folder.
The same version uploaded again is reported as already imported; an older
version is refused. An upload not confirmed within an hour is discarded.

**Remove** on a pack row takes the pack off the server: its GIFs leave the
catalog (their documents stay, saved GIFs keep working), its archives leave
the packs folder and its version record is dropped. A pack that is an
unpacked sub-folder of the packs folder must be deleted there by hand first.

**By hand:** put the pack -- the `.zip`, or the unpacked folder with `pack.json` at its
root -- into `TELESRV_GIF_PACKS_DIR` (default `data/gif-packs`). It is
imported:

* at every start, before clients connect, and
* when an operator runs **GIFs → Rescan folder** in the admin panel (a dry
  run first shows, per pack, what would change).

Every pack in the folder is imported; if two files carry the same `pack_id`,
only the highest version is used. A pack that fails to import (bad digest,
missing file, unknown category, ...) is logged and skipped, it never stops
the server; the other packs still import.

## Versions, re-import and upgrade

The server records the imported version of each pack (`gif_packs`).

| The folder has | What happens |
| --- | --- |
| the imported version, same `pack.json` | Nothing: one `pack.json` read. If some of its GIFs went missing from the catalog (storage eviction), they are restored. |
| the imported version, *different* `pack.json` | Refused with "pack content changed without a version bump". Bump `version`. |
| a newer version | Upgrade in place: new GIFs added, changed ones (title, category, order, file) updated, GIFs no longer in the pack removed from the catalog. |
| an older version | Ignored. |

GIFs are matched by `id` within the pack and by content (`sha256`):

* A GIF whose content the catalog already holds reuses that document -- no
  second copy, and the file people already saved or sent stays the same file.
* A catalog entry without a pack (an admin-panel upload, or a GIF from before
  packs existed) that holds the same content as a pack GIF is **adopted** by
  the pack: it keeps its id, its own document and its enabled state and gets
  the pack's title, category and position.
* After the import, entries without a pack that duplicate a pack GIF's
  content, and entries whose document is gone, are removed from the catalog.
* Removing a GIF from the catalog never deletes its document: saved GIFs and
  messages keep working. A document nothing holds any more is left to the
  storage retention sweep. Catalog entries are media holders, so the sweep
  never deletes a GIF the catalog still shows.

An operator's enabled/disabled choice survives upgrades; title, category and
order come from the pack on every upgrade, and a pack GIF deleted from the
catalog would come back with the next start. That is why the admin panel
refuses category, order and delete edits on pack GIFs (they show a lock) and
offers only enable/disable; change the pack and upload a new version instead.

## Format

```
owpengram-gifs-v1.zip
├── pack.json
└── gifs/
    ├── angry-computer.mp4
    └── ...
```

```json
{
  "format": 1,
  "pack_id": "owpengram-gifs",
  "name": "OwpenGram GIFs",
  "version": 1,
  "author": "OwpenGram",
  "description": "Reaction GIFs for the GIF picker.",
  "gifs": [
    {
      "id": "angry-computer",
      "title": "Angry Computer",
      "category": "Anger",
      "file": "gifs/angry-computer.mp4",
      "sha256": "9f0c...64 hex chars",
      "width": 320,
      "height": 240,
      "duration": 2.4
    }
  ]
}
```

| Field | Rule |
| --- | --- |
| `format` | `1`. |
| `pack_id` | 1-64 chars `a-z 0-9 - _`. Never change it: it is the pack's identity on every server. |
| `name`, `author`, `description` | Shown in the admin panel. `name` is required. |
| `version` | Integer >= 1. Bump it for every change, however small. |
| `gifs` | 1..10000 GIFs, **in picker order** (a GIF's position is its sort order). |
| `gifs[].id` | 1-64 chars `a-z 0-9 - _`, unique in the pack. Never reuse an id for a different GIF. |
| `gifs[].title` | 1-128 bytes. Typed searches match it. |
| `gifs[].category` | Exactly one of `Love`, `Approval`, `Disapproval`, `Cheers`, `Laughter`, `Astonishment`, `Sadness`, `Anger`, `Neutral`, `Doubt`, `Silly` -- the titles of the GIF picker's emoji groups (`internal/seed/catalog/emoji_groups.json`). |
| `gifs[].file` | Relative path inside the pack, `.mp4`, listed once. |
| `gifs[].sha256` | Lowercase hex sha256 of the file; checked on import. Two GIFs may not share content. |
| `gifs[].width`, `height` | Pixel size of the video (1-4096); checked with ffprobe when the server has it. |
| `gifs[].duration` | Seconds, > 0. |
| `gifs[].enabled` | Optional, default `true`; `false` imports the GIF hidden. |

Unknown fields are rejected (a typo must not silently drop data).

### The MP4 files

Clients play a document as a GIF only when it is a silent H.264 MP4, so the
files are stored exactly as shipped -- the server does not re-encode them.
Make them with:

```
ffmpeg -i in.gif -map 0:v:0 -an \
  -vf "scale=ceil(iw/2)*2:ceil(ih/2)*2:flags=lanczos" \
  -c:v libx264 -preset veryfast -crf 23 -pix_fmt yuv420p \
  -movflags +faststart out.mp4
```

(the same settings the server uses for GIFs uploaded in the admin panel).

**At most 50 MB per file** (`gifpack.MaxFileSize`, the same limit as an
admin-panel upload). The pack repository's checker and `gifpack-build add`
refuse a bigger file, and the server refuses a pack carrying one as a whole
-- nothing of it is imported -- with an error naming the file, e.g.
`gif "x": gifs/x.mp4 is 61.2 MB, over the 50 MB limit for a pack GIF`.
For a long or large source GIF lower the frame rate and size, e.g. add
`fps=15,scale='min(480,iw)':-2` to the filter and raise `-crf` to 28.

## Category search

A category tap in the GIF picker sends that emoji group's emoticons as the
`@gif` query; the server maps them back to the group title and returns the
enabled GIFs with that `category`, in pack order. A category with no GIFs
shows an empty picker. Any other query is a title search over the whole
catalog (matches first, then the rest).

Results come 50 per response. When there are more, the response carries
`next_offset` (the position of the next page, e.g. `50`, `100`); the
desktop, Android and web clients ask for the next page with it as the GIF
panel is scrolled, so every GIF of a big category is reachable. The last page
has no `next_offset`.

## Moving a server from the old GIF seed folder

Before GIF packs the catalog was filled from loose files in
`TELESRV_GIF_SEED_DIR` (`data/gifs`). That setting is now ignored with a
start-up warning. After the server runs a version with GIF packs and the
pack import has been checked in the admin panel (GIFs -> GIF packs shows every
pack GIF "In catalog"), remove the setting and archive the old folder. From
the server folder (`~/owpengram-server` on the public server):

```
cp -p .env .env.bak-$(date +%Y%m%d)-gifseed
sed -i '/^TELESRV_GIF_SEED_DIR=/d' .env
grep -c '^TELESRV_GIF_SEED_DIR=' .env          # expect 0
tar -czf ~/gifs-seed-$(date +%Y%m%d).tar.gz -C data gifs
tar -tzf ~/gifs-seed-$(date +%Y%m%d).tar.gz | wc -l   # the file count of data/gifs
rm -rf data/gifs
./owpengram-ctl restart
```

Nothing reads `data/gifs` any more, so removing it changes nothing in the
catalog; the archive is only a keepsake of the original GIF files.
