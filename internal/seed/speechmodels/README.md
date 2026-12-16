# On-device speech models (messages.getTranscriptionModels)

The server lists these files to the clients for on-device dictation and voice
message transcription. The files themselves are not in this repository: the
manifest in `speechmodels.go` pins each one to a commit of the upstream
repository and its sha256, and the server downloads them in the background
after startup (`files.Service.SeedSpeechModels`). It stores each once in blob
storage as a system document and serves it as upstream gzipped it.

## Source and license

- Repository: https://github.com/dkaraush/tinyasr (tinyasr, tinylid, tinypar
  and the recognizer packs in `models/`), by its upstream authors.
- License: GNU General Public License v3.0 or later. Upstream's license covers
  "the model files in `models/`". The full text is in [`LICENSE`](LICENSE).
- Training data: the models were trained primarily on
  [YODAS v3](https://huggingface.co/datasets/espnet/yodas3) (ESPnet,
  [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/)), a corpus of
  Creative Commons-licensed YouTube audio; see the dataset card for per-source
  attribution.
- Voice activity detection: [Silero VAD](https://github.com/snakers4/silero-vad)
  (MIT), as shipped in upstream's `models/silero_vad.onnx.gz`.

## Files and commits

Every file comes from `https://raw.githubusercontent.com/dkaraush/tinyasr/<commit>/models/<file>`,
at the last upstream commit that changed it (checked 2026-12-16 against
upstream `fe093cb`). Sizes are of the gzipped file.

| File | Commit | Size | Min. library version |
|---|---|---|---|
| tinylid.bin.gz | 25cfa0b | 3,878,012 | 1 |
| silero_vad.onnx.gz (Silero VAD v5) | 3a60772 | 1,945,092 | 1 |
| silero_vad.onnx.gz (Silero VAD v6) | 890dcd1 | 1,936,861 | 7 |
| tinypar.tpar.gz | 7c066a2 | 714,848 | 8 |
| en-ru-uk, en-es-it-pt, uz, en-fa, en-km (.tzf.gz) | 5807974 | 30.1–34.2 MB | 3 |
| ar.tzf.gz (TZF4) | 42d8e11 | 31,301,696 | 4 |
| ar.tzf.gz (TZF7) | 890dcd1 | 31,288,207 | 7 |
| id-ms, fr-de | 9340f7f | 31.3 / 32.3 MB | 4 / 5 |
| tr-az | 010dff5 | 31.3 MB | 4 |
| zh | 2b451db | 37.2 MB | 6 |
| hi-mr-ur | bcf0eb1 | 31.8 MB | 6 |
| pl-cs-sk | 074a327 | 31.8 MB | 6 |
| 26 zapformer packs (bg-sr-hr-bs-sl-mk … tk) | 3538f9f … 0b6d23a | 35.8–39.7 MB | 9 |

43 records, 1,394,263,125 bytes in all. The exact commit, sha256 and
languages of each are in `speechmodels.go`.

## Versions

A client asks with its tinyasr library version; for each line (file name) it
gets the newest seeded record it can read. The minimum version of a file is
the oldest library whose loader accepts it: TZF3 → 3, TZF4 → 4, TZF5 → 5,
TZF6 → 6, TZF7 → 7, TZF7 with `arch=zapformer` → 9; Silero VAD v6 needs 7
(older libraries read only v5), tinypar 8. tinylid's format (TLID v1) loads
everywhere. With the pins of 2026-12-16 (iOS `58acbfd`, desktop `e034289`:
version 6; Android `70dc778`: version 9), iOS and desktop get 14 records and
Android 41.

## Updating

A new or changed upstream file is a new record with a new `DocumentID` and
`AccessHash` (clients cache a model by document id). Keep an older record when
older clients cannot read the new file, with its own `MinVersion`. A pack's
`Languages` are the codes in its header (`lang.0`, `lang.1`, … of the TZF text
settings), in the file's order.
