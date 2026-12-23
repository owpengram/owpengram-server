# Self-hosted language model: deploy runbook

This sets up translation (`messages.translateText`) and the AI writing tools
(compose with tones, proofread, emojify, translate-while-composing, rich
compose, per-chat styles) on the production host. They run on a local model,
on the CPU, with no external API and no API key. No message text leaves the
server.

- Runtime: llama.cpp `llama-server`, tag `b13005`, built from source.
- Model: Google Gemma 4 E2B instruct, Q4_K_M GGUF (since 2026-12-23; E4B
  before, still available as `LLM_MODEL=gemma4-e4b`). The licence is
  Apache-2.0. It is pinned by Hugging Face revision and checked by sha256.
- Shape: one process under pm2 (`owpengram-llm`), next to `owpengram-server`
  and `owpengram-whisper`. It listens on `127.0.0.1:8179` only.
- Who can use it:
  - Translating a single message is free.
  - Translating a whole chat (the translate bar or auto-translate) needs
    Premium, except in channels with autotranslation.
  - The AI tools need Premium.

Run every step as `onysd` (the pm2 user) on the prod host, unless the step
says otherwise.

## 0. Before you start

| What | Check |
|---|---|
| Disk | `df -h ~`: about 7 GB free (5 GB model, 1 GB build tree). |
| RAM | `free -g`: about 7 GB available. The model uses about 5.1–5.5 GB resident at the default settings. |
| CPU | `grep -c avx2 /proc/cpuinfo` is not 0. The Ryzen 9 5900X has AVX2. |
| Packages (sudoer, once) | `sudo apt-get install -y build-essential cmake git curl` |
| pm2 | `pm2 ls` shows `owpengram-server` (and `owpengram-whisper`). |
| Server build | owpengram-server is built from a commit that contains `deploy/llm/` and the self-hosted provider: `feat/self-hosted-llm`, or `dev`/`main` once it is merged. |

## 1. Install the model server

```bash
cd ~/owpengram-server            # the deployed checkout
git pull                         # must contain deploy/llm/
deploy/llm/install.sh
```

What the script does:

1. Clones llama.cpp `b13005` into `~/owpengram-llm/src` and checks the commit
   (`0a069810e605f3d5486bfea489164dba46647614`).
2. Builds `llama-server` statically for this CPU (AVX2/FMA). This takes
   5–10 minutes at `nice 10`, with 8 jobs.
3. Downloads `gemma-4-E2B-it-Q4_K_M.gguf` (3.1 GB) and checks it against
   sha256 `740185b2…1e4ec34b8`.
4. Writes `~/owpengram-llm/llm.env`: 12 threads, 1 slot, 8192 context,
   port 8179.
5. Smoke-tests one translation on a spare port and prints the cold latency
   and RSS.
6. Starts `owpengram-llm` under pm2 (`--max-memory-restart 9G`), runs
   `pm2 save` and waits for it to become healthy.

Re-running it is safe. Useful variants:

- `deploy/llm/install.sh --no-pm2` builds and tests only.
- `LLM_MODEL=qwen3-4b-2507 deploy/llm/install.sh` uses the smaller, faster
  fallback model (weaker Ukrainian).
- `LLM_THREADS=6 deploy/llm/install.sh` gives the model fewer cores.

Check it:

```bash
deploy/llm/health.sh            # "[ok] llama-server on 127.0.0.1:8179: chat completion in N ms"
pm2 logs owpengram-llm --lines 30
ss -ltnp | grep 8179            # must show 127.0.0.1:8179, never 0.0.0.0
```

## 2. Configure owpengram-server

Edit owpengram-server's `.env`. Replace the existing `TELESRV_AI_PROVIDERS=local`
line and add these lines:

```dotenv
TELESRV_AI_PROVIDERS=llm
TELESRV_AI_LLM_KIND=openai_chat
TELESRV_AI_LLM_BASE_URL=http://127.0.0.1:8179/v1
TELESRV_AI_LLM_MODEL=owpengram-llm
TELESRV_AI_LLM_MAX_OUTPUT_TOKENS=1024
TELESRV_AI_LLM_MAX_CONCURRENCY=1
TELESRV_AI_LLM_MAX_QUEUE=16
TELESRV_TRANSLATION_PROVIDERS=llm
TELESRV_AI_TIMEOUT=90s
TELESRV_TRANSLATION_TIMEOUT=90s
TELESRV_AI_RATE_LIMIT=10
TELESRV_AI_RATE_WINDOW=1m
TELESRV_TRANSLATION_RATE_LIMIT=40
TELESRV_TRANSLATION_RATE_WINDOW=1m
```

Notes:

- Do not set `TELESRV_AI_LLM_API_KEY`. The model server needs no key, and
  telesrv sends no `Authorization` header when the key is empty.
- Two settings already default to `true`, so they need no line. Write them
  only to turn a gate off:
  - `TELESRV_AI_PREMIUM_ONLY` gates the AI tools.
  - `TELESRV_TRANSLATION_CHAT_PREMIUM_ONLY` gates whole-chat translation.
- `MAX_CONCURRENCY=1` matches the server's single slot. Up to 16 more
  requests wait, and the rest fail at once with `TRANSLATION_TIMEOUT` /
  `AICOMPOSE_TIMEOUT`. Clients show these as a temporary failure.
  - A waiting request also fails when its 90 s timeout ends.
  - Measured on the test laptop, one slot was faster than two: 2
    concurrent requests took 11.0 s in a queue and 18.5 s in parallel.
- The rate limits are per account and per minute:
  - **AI: 10 operations.**
  - **Translation: 40 translated texts.** A 20-message batch from the
    translate bar counts as 20.

  Together with the queue bound, one account cannot keep the CPU busy.
- Leave `local` out of `TELESRV_AI_PROVIDERS`. With `llm,local`, a model
  failure would quietly return the user's own text, only whitespace-trimmed,
  as the "AI result".

Then restart:

```bash
./owpengram-server.sh restart
```

At startup, the log must not contain `AI compose provider skipped` or
`translation is enabled but has no remote provider`.

## 3. Verify with a client

1. **App config.** Clients now get `translations_manual_enabled` and
   `translations_auto_enabled` = `"enabled"`. Restart the client or wait for
   its next app config refresh.
2. **Free account.**
   - Message menu → Translate works.
   - The chat translate bar opens the Premium upsell.
   - AI compose (the magic-wand button) opens the Premium upsell.
3. **Premium account.**
   - The translate bar translates the visible messages.
   - AI compose works: tones, Proofread, Emojify, and Translate to another
     language.
   - Desktop "Create with AI" writes a message from a prompt.
   - A chat style (Desktop: compose AI → style for this chat) stays set after
     you send a message and after a restart.
4. **Load.** `top`: `llama-server` uses up to 8 cores (shown as up to 800%)
   at nice 10 only while a request runs. Otherwise it is idle at about
   5.1–5.5 GB RSS.

## 4. Resource budget (prod: Ryzen 9 5900X, 12C/24T, 31 GB)

| | |
|---|---|
| RAM | about 4.1–4.5 GB resident with E2B: model, KV cache, one slot of 8192 tokens (4.13 GB measured on prod, 2026-12-23; E4B was 5.07 GB). pm2 restarts it above 9 GB. |
| CPU | 12 threads at nice 10, busy only while it generates. whisper also uses 8 threads at nice 10. If both are busy, the kernel shares the cores and telesrv/Postgres still come first. |
| Disk | 3.1 GB model + ~1 GB build tree in `~/owpengram-llm`. |
| Latency | See section 7: measured on a weaker machine, estimated for prod. |

To give the model fewer cores, set `LLM_THREADS=6` in `~/owpengram-llm/llm.env`
and run `pm2 restart owpengram-llm`.

## 5. Operations

- Logs: `pm2 logs owpengram-llm`. telesrv logs `ai compose completed` /
  `ai compose provider failed` with lengths only, never the text, unless
  `TELESRV_AI_LOG_CONTENT=true`.
- Health: `deploy/llm/health.sh`. It exits 0 when healthy and works with cron
  or monitoring.
- Restart: `pm2 restart owpengram-llm`. In-flight requests fail with a timeout,
  and clients retry.
- Upgrade the model or llama.cpp:
  1. Change the pinned values in `deploy/llm/install.sh` (commit, revision,
     sha256) in the repo.
  2. Pull the change.
  3. Run `deploy/llm/install.sh` again.

## 6. Rollback

Turn the features off by restoring the old `.env` lines (`TELESRV_AI_PROVIDERS=local`
and no `TELESRV_TRANSLATION_PROVIDERS`). Then run `./owpengram-server.sh restart`.

- Translation then answers `TRANSLATIONS_DISABLED`, and clients hide its
  buttons after the next app config refresh.
- AI compose falls back to whitespace cleanup.

Then free the RAM:

```bash
pm2 delete owpengram-llm && pm2 save
# optional: rm -rf ~/owpengram-llm
```

## 7. Benchmark notes

The benchmark ran on the Linux build laptop, not prod: i7-3632QM, 4C/8T, AVX
only (no AVX2), DDR3. It used 4 threads, llama.cpp b13005 and Q4_K_M. Each
model got the same 8 translations (uk/ru/en/zh/de, with markup) and 2 compose
rewrites.

| Model (licence) | RSS | Gen tok/s | Avg / max per request | Quality notes |
|---|---:|---:|---:|---|
| **Gemma 4 E4B it** (Apache-2.0), thinking off | 4.9 GB | 6.2 | 6.5 s / 10.0 s | Best. Natural Ukrainian and Russian, keeps `<x1>`/`{{1}}`, correct compose. |
| Qwen3-4B-Instruct-2507 (Apache-2.0) | 3.1 GB | 7.5 | 6.7 s / 12.0 s | Broken Ukrainian grammar ("Відбувається ми ще зустрінемо"). |
| Qwen3.5-4B (Apache-2.0) | 3.4 GB | 6.2 | 9.0 s / 15.2 s | Good translation, garbled Ukrainian compose. |
| Qwen2.5-7B-Instruct (Apache-2.0) | 4.7 GB | 4.6 | 11.0 s / 19.9 s | Leaves words untranslated ("Hey!", "downtime"). |

Gemma 4 with thinking left on put its reasoning into the answer in 4 of 10
cases. `run.sh` therefore sets `enable_thinking=false` in the chat template.

Expected on prod: the laptop's prompt speed (about 18 tok/s) is limited by
compute, and its generation speed (about 6 tok/s) by memory bandwidth. The
5900X with AVX2/FMA, 8 threads and DDR4 should do roughly:

- **prompt:** 120–180 tok/s;
- **generation:** 13–18 tok/s;
- **a typical chat message:** about 1.5–3 s to translate;
- **a compose rewrite:** about 2–4 s.

This is an estimate. Re-measure it after install with `deploy/llm/health.sh`
and the latency the installer prints.

Other measurements on the laptop, with `run.sh`'s flags, the server's real
translation prompt and 1 slot:

- **Single translations:** 5.5–7.2 s each.
- **Concurrent requests:** 2 finished in 11.0 s, and 4 in 22.0 s, served
  one after another.
- **Health check completion:** 1.3 s.
- **RSS:** 5.07 GB.

With 2 slots, 2 concurrent requests took 18.5 s.

Throughput is about one request per 2–3 s on prod. Whole-chat translation of
a 20-message screen therefore takes about 40–60 s in the worst case: there is
no cache hit, and the request is sent in batches as the user scrolls. Repeated
texts come from a 24 h in-process cache.
