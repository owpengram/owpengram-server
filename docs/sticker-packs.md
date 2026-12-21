# Sticker and custom emoji packs

Built-in sticker sets, custom emoji sets and the system sets (animated
emoji, dice, status and topic emoji, reactions, message effects) come from
**sticker packs**: a `pack.json` manifest plus the files it lists, versioned
and upgraded in place, the same way the GIF picker's catalog comes from
[GIF packs](gif-packs.md).

The server repository ships **no sticker or emoji sets of its own**. Pick
the ones you want:

| Repository | Packs |
| --- | --- |
| `owpengram-stickerpacks` | `owpengram-animals` (Animals), `owpengram-classic-stickers` (Classic Stickers) |
| `owpengram-emojipacks` | `owpengram-classic-emoji` (Classic Emoji) |

Each pack is a release asset `<pack_id>-v<version>.zip`. The full format
(every field, limits, how to build a pack) is `FORMAT.md` in those
repositories; a summary is [below](#format-summary).

## The system pack

The system sets come from the **system pack** the server ships, unpacked in
`data/system-pack` (`TELESRV_SYSTEM_PACK_DIR`), pack id `owpengram-system`:

* the animated emoji set and its animations, the generic emoji animations,
* the six dice (🎲 🎯 🏀 ⚽ 🎳 🎰), Premium and TON gift stickers,
* the default status emoji and topic icons,
* the available reactions and the message effects.

It is imported at every start, before the sticker packs; an unchanged pack
costs a `pack.json` read and one look at the database, and a set or file of
it that went missing is put back ("repaired"). A server update that brings a
newer version upgrades it in place, keeping set and document ids. It is not
optional (animated emoji, dice, reactions and effects depend on it), so the
admin panel lists it as *Built in* without *Remove*, and a system pack
dropped into the packs folder or uploaded is refused.

Today it holds Telegram's exported assets, the same files the old sticker
seed shipped. Replacing them with OwpenGram's own (Fluent-style) versions is
a new version of the same pack: keep `pack_id` `owpengram-system`, the set
`id`s / `access_hash`es / `system_key`s and the reaction emoji; give changed
files new `document_id`s (a pinned document id can't change its bytes); bump
`version`.

## Installing a pack

**From the admin panel:** Stickers (or Emoji) → **Upload pack**. Choose or
drop the `.zip` (up to 512 MB). The server stores it aside, checks every
file (checksum, size, that a `.webm` is WebM / a `.tgs` is gzip / a `.webp`
is WebP, the per-type size limit, the thumbnails) and dry-runs the import.
The window shows the pack, its version, what the import would do (new sets,
adopted sets, updated sets, removed sets and stickers, new and reused files)
and a preview of every set: WEBM stickers play, WEBP/PNG are shown as they
are, TGS stickers by their thumbnail. Nothing changes until you confirm.
Confirming moves the archive into the packs folder as
`<pack_id>-v<version>.zip` -- so every later start keeps seeing it --
imports it, and deletes older archives of the same pack from the folder.
The same version uploaded again is reported as already imported; an older
version is refused. An upload not confirmed within an hour is discarded.
Both pages upload into the same folder; a pack's sets appear on the page of
their kind.

**Remove** on a pack row (dry run, then confirm) takes the pack off the
server: its sets are deleted the way *Delete set* deletes one (people who
added them lose them from their lists; the files stay, so stickers already
sent keep showing), its archives leave the packs folder and its version
record is dropped. A pack that is an unpacked sub-folder of the packs folder
must be deleted there by hand first.

**By hand:** put the `.zip` (or the unpacked folder with `pack.json` at its
root) into `TELESRV_STICKER_PACKS_DIR` (default `data/sticker-packs`). It is
imported at every start, before clients connect, and by **Rescan folder** on
the Stickers / Emoji page (a dry run first shows what would change). If two
files carry the same `pack_id`, only the highest version is used. A pack
that fails (bad checksum, missing file, conflict, ...) is logged and
skipped; it never stops the server.

## What the panel lets you change

A pack set's title, stickers, order and existence come from the pack: the
next import would undo a hand edit. So for a pack set the panel shows the
title and order with a lock, has no *Add sticker* / *Remove* / *Delete*, and
the server refuses those edits too. **Archive / Unarchive** stays yours: it
hides a set from Trending without touching the pack, and survives upgrades.
Whether a set is in Trending at all, and where, is the pack's
`featured` / `featured_order`.

The system sets (animated emoji, dice, gifts, status and topic emoji) are
listed on the Stickers page with a *System* badge and are read-only there,
archive included: clients address them by their system key and rely on
their content.

Sets made in the panel, by users or by bots are not affected by any of this.

## Versions, re-import and upgrade

| The folder has | What happens |
| --- | --- |
| the imported version, same `pack.json` | Nothing (one `pack.json` read). If some of its sets or files went missing, they are restored ("repaired"). |
| the imported version, *different* `pack.json` | Refused: "pack content changed without a version bump". Bump `version`. |
| a newer version | Upgrade in place, see below. |
| an older version | Ignored. |

Sets are matched by their pinned `id`, documents by their pinned
`document_id`; ids never change, so installs, favourites and stickers in old
messages keep working:

* A set the server already has under the same id and access hash, made by
  the old seed, is **adopted**: it keeps its id, the people who added it and
  its archive state, and takes the pack's title, stickers and order.
* A document the server already has under the same id with the same bytes
  (sha256 and size) is **reused**: no upload, only its metadata (attributes,
  thumbnail, date) is rewritten from the pack.
* A changed title, sticker list, emoji or keywords changes the set's hash,
  so clients refetch the set.
* A sticker no longer in a set leaves it; a set no longer in the pack is
  deleted. **No file is ever deleted by an import or a Remove**: a document
  that nothing holds any more (no set, message, favourite, recent list...)
  is left to the storage retention sweep, exactly like a sticker a user
  removed from their own set.

Refused as a whole (nothing of the pack is written), naming the item:

* a pinned set id that belongs to a user's or bot's set, or to another pack;
* a pinned set id with a different access hash;
* a pinned document id with different bytes or a different access hash;
* a `system_key` held by another set;
* a second system pack (another `pack_id` of kind `system`).

A set whose `short_name` belongs to another live set on this server is
skipped with a warning (shown in the dry run); the rest of the pack imports.

Pack sets sort before every other set of their kind (their sort order is
`featured_order` - 1 000 000), so a pack's sets lead Trending and the
lists, in `featured_order`; equal orders fall back to the set id.

## Format summary

```
owpengram-animals-v1.zip
├── pack.json
├── LICENSE.txt            (optional root texts: LICENSE, ATTRIBUTION, NOTICE, README)
└── BasicAnimals/
    ├── 1279...001.webm
    ├── 1279...001.thumb.webp
    └── ...
```

* `format` 1, `pack_id` (never change it), `kind` `stickers` | `emoji` |
  `system`, `name`, `version` (bump on every change), `license` (required).
* `sets[]`: pinned `id` / `access_hash`, `short_name` (the
  `t.me/addstickers/<short_name>` name), `title`, `type` `stickers` | `masks`
  | `emoji`, `format` `video` | `animated` | `static`, `featured`,
  `featured_order` (default 1000), `installed_by_default`, items.
* `items[]`: pinned `document_id` / `access_hash`, `file`, `sha256`, `size`,
  `mime`, `width` / `height` / `duration`, `emoji` (1-20), `keywords`,
  `thumb` (≤ 32 KB WebP/PNG/JPEG) with `thumb_sha256`.
* File limits: video stickers 256 KB, animated (TGS) 64 KB, static 512 KB;
  emoji 64 KB (static 128 KB); 1-120 stickers per set, 1-200 emoji.
* A `system` pack also carries `documents` (loose documents), `reactions`
  and `effects`, and its sets carry a `system_key`; it may give item
  `attributes` verbatim. Unknown fields are refused.

## The old sticker seed

Before packs, `TELESRV_STICKER_SEED_DIR` (`data/sticker-seed`) was scanned
at every start. The server no longer ships it. The setting still works with
two rules: it is read only while no system pack is installed (in practice
never, since the server ships one), and it never writes a set a pack owns.
It never deleted anything, so the sets it imported stay; the system pack and
the sticker packs adopt them with the same ids.

## Moving a server from the seed to packs

On the public server (`~/owpengram-server`):

1. **Deploy** this version. Migration `20261228100000_sticker_packs` adds
   `sticker_packs`, `sticker_sets.pack_id` / `featured_hidden`. The pull
   removes `data/sticker-seed` from the checkout and adds
   `data/system-pack`. At the first start the system pack **adopts** the 13
   system sets with their ids; every document already exists with the same
   bytes, so nothing is uploaded, only document metadata is rewritten (this
   also fixes the `stickerset` access hash in the attributes of the 240
   animated emoji / emoji animation documents the old seed imported twice).
   Reactions and effects keep their documents. Check the log:
   `system pack import complete ... status imported, sets_adopted 13,
   uploaded 0`, then `system pack installed; old sticker seed not read`, no
   ` ERROR ` line; then dice, animated emoji, reactions, effects, a status
   emoji in a client. Classic Emoji, Classic Stickers and Animals stay in
   the database as they are.
2. **Stickers → Upload pack** `owpengram-animals-v1.zip`, then
   `owpengram-classic-stickers-v1.zip`; **Emoji → Upload pack**
   `owpengram-classic-emoji-v1.zip`. Each dry run must say *New pack* with
   *Adopted 1*, *New files 0*, *Reused* = the set's size, *Skipped* none.
   Anything else (a conflict, a skip, new files) -- stop and look. Confirm.
   The sets keep their ids and titles; Animals and Classic Stickers stay
   first in Trending.
3. Check `/addstickers/BasicAnimals`, Trending in a client, a sticker from
   one of the sets in an old message.

Rollback: Remove a sticker pack (its sets are soft-deleted, files stay). The
previous binary ignores the new table and columns, so going back to it is
safe; it would need `data/sticker-seed` back only to re-import sets, which
it never needs for sets it already has.
