<p align="center">
  <img src="assets/readme/hero.svg" alt="MiniMax Music 3 Web Interface Hero Banner" width="100%">
</p>

<h1 align="center">MiniMax Music 3 Web Interface</h1>

<p align="center">
  <strong>A self-hosted web console for text-to-song inference.</strong><br>
  Turn text ideas, tagged lyrics, and style captions into full stereo M4A audio tracks (192 kbps AAC) —
  on <strong>MiniMax Music 3</strong>, or on <strong>YuE2</strong>, which plans the song as an editable
  score before it writes any audio.
</p>

<p align="center">
  <a href="https://repowise.dev/repo/sruckh/minmaxmusic3-web"><img src="https://api.repowise.dev/badge/health/sruckh/minmaxmusic3-web.svg" alt="Code health"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/sruckh/minmaxmusic3-web?logo=go" alt="Go version"></a>
  <a href="https://github.com/sruckh/minmaxmusic3-web/commits/main"><img src="https://img.shields.io/github/last-commit/sruckh/minmaxmusic3-web" alt="Last commit"></a>
</p>

<p align="center">
  <a href="#overview">Overview</a> •
  <a href="#features">Features</a> •
  <a href="#architecture">Architecture</a> •
  <a href="#quick-start">Quick Start</a> •
  <a href="#backup--restore">Backup</a> •
  <a href="#authentication--administration">Authentication</a> •
  <a href="#api-reference">API Reference</a> •
  <a href="#configuration">Configuration</a> •
  <a href="#development">Development</a>
</p>

---

## Overview

**minmaxmusic3-web** is a self-hosted web application for generating music from text. Users can describe a sound, draft structured lyrics, set style parameters, and generate high-quality audio files.

It supports **three inference engines**, and the model is a property of each song rather than of the deployment:

| Engine | Modes | What it is |
|---|---|---|
| **MiniMax Music 3** | create | Sings tagged lyrics at a length you choose, from a structured style caption. |
| **YuE2** | create, cover, edit | Plans the song as an ABC score first, then realizes it as audio — so the score can be re-rendered with a different arrangement or tempo, and an existing recording can be re-styled. Which of these to use depends on what should survive; see [Reworking a Song](#-reworking-a-song--which-tool-to-use). |
| **[ACE Music](https://acemusic.ai/) V1 Flash** | create, cover, transcribe, compose, render, variations, retake | Live stereo preview, editable ABC, MP3 and lossless FLAC. |

Choose a model on Generate. The app records that choice with each job and adjusts the available controls, section tags and assistant prompts. YuE2 and Flash are independently optional. Without either configuration the selector shows MiniMax alone.

The application is **multi-user and closed by default**: every route except sign-in, registration, the signed-cover route, and the health check requires an approved account, and every song is private to the account that generated it until its owner explicitly shares it. See [Authentication & Administration](#authentication--administration) before deploying — an instance with no administrator credentials configured starts and reports healthy, but nobody can ever be approved.

---

## Features

### 🎵 Text-to-Song Music Generation
- Generate tracks from lyrics and style captions. MiniMax supports up to 300 seconds, YuE2 chooses its length, and Flash supports up to 600 seconds.
- MiniMax and YuE2 use stereo M4A (192 kbps AAC). Flash preserves native MP3 and FLAC files.

### 🎛 Three Engines, Chosen Per Song
- **ACE Music V1 Flash** — choose a task, then configure duration, BPM, key, beats per bar, seed and optional per-stage sampling. Leave optional fields blank for worker defaults.
- **MiniMax Music 3** — tagged lyrics and a structured style caption, at a length you pick.
- **YuE2** — style and lyrics in, with the model planning an ABC score before any audio. It sets its own length, so the duration control is not offered.
- The engine is the **first choice on the form**, because it governs everything below it: the section-tag vocabulary, the shape of the style field, and which configuration options appear. MiniMax's tags include `Post-Chorus` and `Solo`; YuE2's prompt names a narrower set that includes `Interlude`. Showing one list for both would teach a model tags it has no concept of.
- An **Instrumental** toggle replaces inferring it from an empty lyric box — an empty box cannot distinguish "no words" from "not typed yet", and the worker treats those differently.
- A song **records which engine made it**, and the History list shows it.

### ACE Music V1 Flash

- **New song** accepts 4,096 characters of style and lyrics combined. Empty lyrics mean instrumental. Explicitly choosing Instrumental preserves the hidden lyric draft without sending it for generation.
- **Cover** or **Transcribe** a recording (up to 64 MiB, 0.08–600 seconds) from upload or your own History. Preserve melody with or without chords. Flash extracts music, not words: supply reviewed lyrics or explicitly choose Instrumental for a cover.
- **Compose score only** creates notation. Use **Edit and render score** in History to change ABC, preview key or tempo edits and validate complete bars. Compare any trimmed result before accepting it. Validation contacts the worker and can wake a billable GPU; editing locally does not.
- **Variations** creates 2–8 separate takes sequentially. Finished children remain in History if a batch stops early. Continuing a batch can generate more billable takes.
- **Listen live** joins the current audio preview. A slow listener may skip ahead. Leaving the page does not stop generation. Reopen Generate or History to check progress. Pause saves a checkpoint; Resume continues it. Stop keeps available partial work; Cancel abandons it. During publication, wait for the result. After a disconnect, check status rather than submitting another song.
- **Delete** removes a finished, failed or stuck Flash run from the active and result panels, deleting its job record, any songs it saved, and their stored files. Running and queued takes must be stopped or cancelled first.
- **Regenerate ending** branches from a compatible checkpoint at a time in seconds or an exact ABC prefix. Checkpoints normally expire after seven days; downloaded audio and scores remain available. An edited score can be rendered as a new take without a checkpoint.

The [Flash worker](https://github.com/sruckh/AceMusicV1Flash) uses **RunPod Load Balancing**, not the queue API. The Go server needs outbound HTTPS and WebSocket access to the endpoint and HTTPS access to signed Backblaze B2 objects. The browser uses only authenticated app requests for generation. Set `MM3_PUBLIC_URL` to the external HTTPS origin and add its exact hostname to the worker’s `SOURCE_HOSTS` for recordings. The signed route must be reachable on port 443 without redirects. Check proxy upload limits, storage for masters, and [model attribution and hosting terms](https://github.com/sruckh/AceMusicV1Flash/blob/main/THIRD_PARTY_NOTICES.md) before enabling access.

### ✂️ Edit — Re-render a Song From Its Score *(YuE2)*
- A YuE2 song carries the score the model planned. Editing re-renders from that score with a new arrangement, tempo or words.
- **Tempo and key are the performance changes, and the server makes them.** Tempo rewrites the score's `Q:` line. **Key** is a picker listing the twelve keys up to six semitones either way, named plainly ("F minor — 2 semitones up"). Choosing one transposes the whole score: every note, chord symbol and key field moves by the same interval, so it is the same tune sung higher or lower. Measured on a live render: the transposed score came back exactly +2 semitones.
- Changing only the `K:` line would *not* do this. ABC note letters are absolute pitches and `K:` only sets which ones are sharp or flat, so a `K:`-only edit bends the melody into another mode. Measured: notes moved by −1 or −2 semitones unevenly, not +2.
- **Meter stays read-only.** Changing it makes the bars the wrong length, which nothing validates: the worker checks score *format* only, and leaves bar arithmetic to a tokenizer it cannot run without a GPU. So there is **no raw-score editor**, and the score travels from the stored copy rather than from a text box.
- Editing re-renders the whole song. The waveform outside the change is not preserved, and the form says so.

### 🎨 Cover — Re-style a Recording *(YuE2)*
- **Start on Generate:** select YuE2 → **Cover a recording**, upload audio under 64 MB, describe the new style and press **Generate cover**. No existing History song is required. The History Cover panel still accepts the song itself, an upload, or a pasted URL. All sources become a URL the worker can fetch.
- **Cover lyrics, in one place:** after uploading the recording, pick **Write new lyrics**, **Use my lyrics** or **Keep original**. **Find original lyrics** identifies the recording (Chromaprint → AcoustID → MusicBrainz → LRCLIB); confirm the match with **Use this song**, or choose **Paste instead**. Lookup never fills your lyrics on its own. If lookup finds nothing or fails, pasted lyrics and transcription still work.
- Lookup sends a fingerprint/duration and recording metadata, **not audio**, to those services. Its temporary upload is deleted after lookup; generating uploads the recording again through the existing signed-source flow. Only text/settings survive navigation: reselect the recording after restoring a draft.
- Lookup needs an application key registered at [AcoustID](https://acoustid.org/new-application), stored as `MM3_ACOUSTID_API_KEY` in the existing root Infisical folder/environment. The image includes `fpcalc`, FFmpeg and ffprobe; local development must provide them too. Missing key/tools disables lookup, not covers. Use the **application/client key**, not the personal user key used for submitting fingerprints. If AcoustID rejects it (provider code 4), lookup reports a configuration error: replace the secret in Infisical and restart the app; `acoustid_key=true` at startup proves presence, not validity. These public services are used non-commercially; respect their terms before commercial use. Requests are capped at 20/day/account, AcoustID at 3/sec and MusicBrainz at 1/sec. Fingerprinting identifies near-identical recordings, not arbitrary performances of the same song.
- **Drafting:** *Write new lyrics* takes a topic and **Draft lyrics**; *Use my lyrics* offers **Adjust phrasing** for words you typed. The proposal appears in place of the lyrics box: **Use draft** replaces only the lyrics (never style or settings); **Keep mine** discards it. Changing the recording, reference, choice or text invalidates a pending proposal. The combined text limit is 32 KiB, never silently clipped. Original words and proposals are not saved in browser drafts.
- Fitting is a **text-only phrasing approximation**: it uses reference line lengths, approximate syllables/stresses and known section order, not audio, a score or measured beats. Unlabelled structure remains uncertain. It cannot guarantee exact sung words; review and listen. AcoustID identifies recordings and does not align replacement lyrics. No new inference parameter or paid GPU step is added.
- YuE2 transcribes the melody and the lyrics, then generates a new version. Supplying your own lyrics is **optional** and takes precedence over the transcription.
- **A cover keeps the recording's melody, tempo and key.** The worker locks generation to the transcribed melody (`cot="melody"`), so a tempo or key written into the style text is ignored — a 77 BPM ballad covered as "112 BPM synth-pop" is still 77 BPM.
- **Style strength decides how far the sound moves.** It is sent as YuE2's `cfg_scale`, as one of three presets, because the usable range is narrow and was found by listening:
  - *Off* sends none, and the model runs unguided. A rock ballad covered as 80s synth-pop came back sounding like the original.
  - *Balanced* (3, the cover default) took on the synth sound with every word intact.
  - *Strong* (4.5) pushes further and may slur words. At 6 the same cover dropped words and finished 12 s short.
- **Use a new seed** gives a different take. Otherwise the seed is copied from the source song, which keeps a derived song a variation of its source.
- The recording reaches RunPod through a **short-lived signed link this app mints**, not through shared object storage: 32 random bytes, stored only as a SHA-256 hash, single-purpose, and expiring in two hours. That TTL has to outlive the queue budget, because the worker does not fetch it until a GPU picks the job up.

### 🧭 Reworking a Song — Which Tool to Use
A song page offers three ways to derive a new song from an existing one. They keep different things, and picking the wrong one is the usual reason a result sounds unchanged.

| You want | Use | What is kept | What can change |
|---|---|---|---|
| The same words in a **new genre, tempo or feel** | **Edit in generator**, then generate | Nothing but what you leave in the form | Everything — the model writes a new melody and score |
| The **same song, re-sung** with new words, a new tempo or a new key | **Edit** panel *(YuE2)* | The stored score: melody, harmony, meter | Lyrics, tempo (`Q:`) and key (the whole score transposed). Style strength is offered but defaults to *Off*, because guidance on an edit is untested. A cover can be re-keyed the same way, by opening it and using Edit, but only if its lyrics were typed in. Words transcribed from the recording are not kept, so they have to be typed in first. |
| The **same melody** in a new arrangement | **Cover** panel *(YuE2)* | The transcribed melody, tempo and key | Instruments and production, through the style text at *Balanced* strength, and the lyrics |

**Edit in generator** is a plain create: it copies the song's title, lyrics, style and seed into the generate form and queues nothing until you submit. It is the one route that honours a tempo or genre change, because nothing constrains the model to the old song. The cost is that the melody is new too — asking the original rock ballad for 80s synth-pop this way produced a 115 BPM song in a different key.

### 🪄 AI Songwriting & Style Assistant
- Integrated AI assistant (`POST /assistant`) that drafts the generate form's contents from a rough idea. It **prefills for review** and never submits.
- **One assistant per engine.** The prompts ask for different documents and the replies are parsed by the engine that produced them:
  - **MiniMax** — `shared/llm-assistant-system-prompt.md`, answered as one JSON payload without duplicated lyrics/caption in prose, parsed by `llm.ParseDraft`. Supplied lyrics are preserved except for requested changes; older fenced replies remain accepted.
  - **YuE2** — `shared/llm-assistant-system-prompt-yue2.md`, answered as labelled plain text (`STYLE:` / `LYRICS:` / `COT:` / `NOTES:`), parsed by `llm.ParseYue2Draft`. Its `NOTES` are shown to the user as the assumptions behind the draft.
  - **Flash** — `shared/llm-assistant-system-prompt-ace.md` (the ACE Music V1 Flash songwriter prompt), answered as markdown with `Title`/`Form` headers and fenced `Caption`, `Lyrics` and `Settings` blocks (or the prompt's JSON variant), parsed by `llm.ParseAceDraft`. Settings fill the title, Flash duration, BPM, key and beats-per-bar fields.
- **Thinking disabled by default**: Sends `thinking: {"type": "disabled"}` and `reasoning_effort: "none"` so reasoning models (e.g. `deepseek-v4-flash`) skip internal thinking delays — without these they can take well over a minute to reply. One 90-second deadline covers the whole request, including its one network retry. The app allows 100 seconds for writes so a readable timeout error can reach the browser.
- **Full-song context:** accepts up to **32 KiB of UTF-8 text**, not the former 4,000-byte clipped prefix. Overlong input is refused with a clear error; it is never shortened before being sent. The form shows its byte count. Replies request up to **16,000 tokens**; provider cutoff/refusal signals and malformed responses have distinct messages, with text preserved on failure.
- **Chat model routing:** all song-engine assistants use the configured `LLM_MODEL_ID`; engine selection changes the prompt/parser, not the chat model. Configure the gateway alias to a warm chat model and exclude cold-start RunPod chat backends. RunPod music inference remains separate and asynchronous.
- **Text-only assistant calls:** draft and style requests use streaming chat responses, folded server-side before returning the result. OmniRoute skips its automatic memory/skill tool injection for streaming requests; non-streaming calls can divert songwriting requests into unrelated media tools and produce unusable drafts.
- **Proxy prerequisite for longer calls:** in Nginx Proxy Manager, edit **only this app's Proxy Host → Advanced** and set `proxy_read_timeout 110s;`. If a timeout directive already exists there, replace it rather than adding a duplicate. Save through NPM so it validates/regenerates its configuration; do not edit generated files or change other hosts. This is an operator setting, not applied by the app. Provider context/output limits still apply independently.
- **Resilient parsing**: both parsers strip `<think>`/`<reasoning>` blocks and fold server-sent-event replies into a single message. The JSON parser then accepts closed code fences, unclosed code fences, or a raw object anywhere in the reply; the labelled parser slices between its labels, tolerates fences the prompt forbids, and normalises an unusable `COT` rather than discarding the whole draft.
- **Style editor (`POST /assistant/style`).** A **✨ Rewrite with AI** link sits under every style box: the generate form (all engines; a MiniMax song is reworked there through *Edit in generator*) and the Edit and Cover panels on a YuE2 song. The user describes a change ("more dreamy, add strings"). The current style, that change and the song's lyrics (context only) go to the engine's style editor. The rewritten style replaces the box, **Undo** restores the old text, and nothing is submitted.
  - **YuE2** — `shared/llm-style-editor-prompt-yue2.md`, one comma-separated line, checked by `llm.ParseYue2Style`.
  - **MiniMax** — `shared/llm-style-editor-prompt.md`, the three-heading caption (Global Metadata, Vocal Details, Arrangement), checked by `llm.ParseMiniMaxStyle`. A reply without all three headings is refused rather than put in the box.
  - **Flash** — a single musical caption, parsed with `llm.ParseYue2Style`; drafts use the songwriter prompt above.
  - The MiniMax and YuE2 editors keep the singer they are given. Choosing a voice belongs to creating a song, not to editing its style.
  - It spends the same daily allowance as the song assistant, because it is the same model.

### ⚡ RunPod Serverless GPU Inference
- Flash uses a dedicated direct connection within the app’s concurrency cap. The two queue clients are: [sruckh/minmaxmusic3-serverless](https://github.com/sruckh/minmaxmusic3-serverless) for MiniMax and [sruckh/Yue2-runpod](https://github.com/sruckh/Yue2-runpod) for YuE2. Both endpoints run under one RunPod account and share its API key.
- Handles job queueing, polling, and audio file downloading with automatic error handling.
- **Per-mode time budgets.** A YuE2 cover transcribes the recording with two model families before it generates anything, so it gets a far longer leash than a create — a single flat budget would kill it mid-transcription and report a timeout for work that was progressing normally.
- **A completed generation is not discarded over a transient failure.** Artifact downloads retry with backoff, and a storage error leaves the job alive for the next poll instead of failing it.
- **A refused submission returns to the queue.** RunPod answers `409 ENDPOINT_PAUSED` when an endpoint has scaled to zero; that is a definitive refusal, so the job waits for capacity rather than failing instantly.

### 👥 Multi-User Accounts & Access Control
- **Approval-gated registration**: anyone can request an account at `/register`; the account is created `pending` and cannot sign in until an administrator approves it.
- **Default-deny routing**: the whole HTTP mux is wrapped in the access middleware, so a route is authenticated-only unless its pattern is on an explicit public allowlist.
- **Partitioned library**: `/history` shows *My Songs* (yours alone, even for an administrator) beside *Community Songs* (everything explicitly shared), each paged independently.
- **Explicit sharing**: songs are `is_public = 0` on creation. Sharing grants reading, never writing — only the owner (or an administrator) can rename, un-share, rework, or delete.
- **Admin dashboard** at `/admin`: approve, disable, or delete accounts, with a pending-request badge in the nav. Disabling revokes live sessions in the same transaction; deleting removes the account's sessions, jobs, songs, and audio files — including any cover recordings it uploaded, and the share links its songs were being served under.
- **Session hardening**: session tokens are stored only as SHA-256; privilege and account status are resolved from the `users` table on every request, so a disable or delete takes effect on the very next request rather than at cookie expiry.

### 💾 Song Library & Playback
- **SQLite Database**: Persists job states and song metadata in `/data/mm3.db` using WAL mode.
- **Off-host backup**: the database is replicated continuously and the audio files are copied on a timer, to an S3-compatible bucket. An empty volume is restored automatically before the app starts. See [Backup & Restore](#backup--restore).
- **Local Timezone Display**: Creation timestamps automatically format in the user's local browser timezone.
- **Named by you**: give a song a title on the generate form; leave it blank and one is derived from the style caption. Either way it can be renamed in place from the history list.
- **Playback & Management**: Dedicated song playback page with audio player, lyrics display, style caption, inline title editing, deletion, and — for the owner — *Edit in generator*, which copies the song back into the form to be reworked.
- **Score metadata, read from the score.** A YuE2 song shows the key, meter and tempo the model chose, read out of the ABC score it wrote. These are outputs, not settings: YuE2 has no request field for them, and putting them in the style line does not control them — measured over six GPU jobs, two of three seeds returned identical tempos with and without the hint, and key and meter were ignored outright.
- **Truncated generations are flagged.** When a stage hits its token cap the song is marked as shorter than it was asked for, so a cut-short take is not mistaken for a finished one.

### 🔒 Secure Deployment
- **Zero Hardcoded Secrets**: Secrets (`RUNPOD_API_KEY`, `LLM_API_KEY`, `ADMIN_USER`, `ADMIN_PASSWORD`) are injected via Infisical Universal Auth machine identities.
- **Administrator credentials never touch the database**: the static administrator is a config-only identity; there is no seeded admin row and no default password.

---

## Architecture

<p align="center">
  <img src="assets/readme/architecture.svg" alt="System architecture: browser, Go server, LLM gateway, RunPod GPU workers for MiniMax Music 3 and YuE2, the /data volume, and off-host backup through restore, Litestream and files-sync" width="100%">
</p>

### Execution Flow
1. **User Request**: The user picks an engine, then enters a song concept into the AI assistant or fills in the generation form. The engine is dispatched to the assistant, which selects that engine's prompt and reply format.
2. **AI Assistant (`POST /assistant`)**: Proxies to OmniRoute / LLM gateway with thinking disabled (`thinking: disabled`), returning a draft the user reviews and edits before submitting.
3. **Job Queue (`POST /jobs`)**: Validates input against **that engine's** rules — MiniMax requires lyrics and a 10–300 s length; YuE2 requires a style and permits an instrumental — and stores a queued job in SQLite (`/data/mm3.db`), recording the engine and mode.
4. **Background Worker**: Dequeues jobs, resolves the RunPod client and request shape **from the job's engine**, submits asynchronously (`POST /run`), polls status (`GET /status/{id}`), fetches the artifact and transcodes it to stereo 192 kbps M4A (`/data/audio/`), stores the planned score beside it, and updates the database. A janitor loop on a slower ticker reaps expired cover links and stale staged uploads.
5. **htmx Polling**: Browser polls `GET /jobs/{id}` and updates the player once generation is complete.

A cover runs a longer path — the form mints a signed link to the recording, and the worker transcribes it before generating:

```text
POST /jobs (mode=cover, uploaded recording) or POST /songs/{id}/cover
  → mint a signed link to the recording        (or pass a pasted URL through)
  → queue job (mode=cover, engine=yue2)
  → worker fetches the link
  → SheetSage2 → melody.abc     ┐ transcription
  → Qwen3-ASR  → lyrics.txt     ┘ then generate
  → generate (melody-conditioned)
  → store the new song
```

---

## Quick Start

### Prerequisites
- **Docker** &amp; **Docker Compose**
- Infisical environment configuration &amp; client secret
- `ADMIN_USER` and `ADMIN_PASSWORD` present in the Infisical project — **without both, the deployment has no administrator and no account can ever be approved.** See [Authentication & Administration](#authentication--administration).
- `RUNPOD_ENDPOINT` and `RUNPOD_API_KEY` for MiniMax. To offer YuE2 as well, add `YUE2_RUNPOD_ENDPOINT`; without it the engine is simply not offered.
- `MM3_LS_BUCKET`, `MM3_LS_ENDPOINT`, `MM3_LS_REGION`, `MM3_LS_KEY_ID` and `MM3_LS_APP_KEY` for the off-host backup — **all five, or nothing starts.** The `restore` service refuses to run without them and the app waits for it. See [Backup & Restore](#backup--restore).

### Bring Up the Stack
Run the bring-up script to decrypt secrets into RAM (`/dev/shm`) and start the application:

```bash
./scripts/up.sh --build
```

This starts four containers: `mm3-app`, plus `mm3-litestream` and `mm3-files-sync` for the backup, and `mm3-restore`, which runs once, exits `0`, and stays stopped. That is normal.

### Verify Container Logs
```bash
docker logs mm3-app --tail 20
```

Expected startup output:
```text
time=2026-08-15T19:04:58.009Z level=INFO msg="config loaded" summary="addr=:8080 web=/app/web db=/data/mm3.db audio=/data/audio in_flight=2 runpod_endpoint=set runpod_key=true llm_base=set llm_model=set llm_key=true llm_thinking=disabled llm_reasoning_effort=none admin_user=set admin_password=true admin_login=true"
time=2026-08-15T19:04:58.012Z level=INFO msg=listening addr=:8080
```

The summary never prints a secret's value — only whether it is present. **Check `admin_login=true` on every deploy.** If either administrator credential is missing you will instead see:

```text
level=WARN msg="administrator login disabled: ADMIN_USER and ADMIN_PASSWORD must both be set"
```

`GET /healthz` still returns `200 OK` in that state and the container is reported healthy, so this warning is the only signal that the instance cannot be administered.

`scripts/up.sh` ends by checking the backup and prints one line for each of the two services. **Read them after every bring-up**, because the app is healthy either way:

```text
up.sh: database replication to the bucket is running
up.sh: audio/uploads sync to the bucket completed a pass — audio verified: bucket 3 object(s) 14676801 byte(s); local 3 file(s)
```

A `WARNING` in place of either means that part of the backup is not working; see [Backup & Restore](#backup--restore).

The second line's tail is the bucket's own contents read back, not a claim that the copy ran: `rclone copy` exits 0 when it has nothing to do, so an empty prefix and a fully synced one are otherwise indistinguishable. Compare its object count against the song library. A bucket one or two files behind is normal — `--min-age 30s` holds back a song still being written until the next pass — but `bucket 0 object(s)` against a non-zero local count is not, and the service says so on stderr.

Beyond bring-up, a quiet log means nothing was refused rather than nothing happened: only failures and state changes are logged. Requests denied for lacking a session are the exception that gets a line, and only when they carry information — a state change, or a cookie that was presented and did not resolve (expired, revoked on restart, or orphaned by a deleted account):

```text
level=WARN msg="unauthenticated request refused" path=/jobs method=POST reason=dead-session ip=203.0.113.7
```

Reading a protected page while signed out is ordinary traffic and is deliberately not logged, so scanners cannot fill the log. `reason=no-session` appears only for those when they attempt a write.

---

## Backup & Restore

The `data` volume holds everything that cannot be regenerated: accounts, songs,
history, and the audio files. It is replicated off-host to an S3-compatible
bucket, because nothing else keeps a copy — a removed volume is otherwise
total loss.

| Service | What it does |
|---|---|
| `litestream` | Continuously replicates `/data/mm3.db` to `s3://<bucket>/mm3/db`. Snapshot every 6 h, kept 7 days. |
| `files-sync` | Copies audio and staged uploads (everything under `/data` but the database) to `s3://<bucket>/mm3/files` every 15 min (`MM3_FILES_SYNC_INTERVAL`, seconds). Uses `rclone copy`, never `sync`, so a mistakenly empty volume cannot erase the backup. Each pass then lists the prefix back and logs the object count and byte total to `/tmp/files-sync.verify`. |
| `restore` | Runs once before the app. When `/data` has no database it restores one from the bucket; when `/data/audio` is missing it copies the files back. With data present it changes nothing. |

**Recovery is automatic.** Bring the stack up on an empty volume and `restore`
repopulates it before the app starts. If the bucket cannot be read, `restore`
exits non-zero and the app does not start — better a stopped app than one that
comes up on an empty database and replicates it over the real one. An empty
bucket (first ever start) is not an error.

Five secrets must be present in the Infisical environment the stack runs from
(`INFISICAL_ENV`, default `dev`): `MM3_LS_BUCKET`, `MM3_LS_ENDPOINT`,
`MM3_LS_REGION`, `MM3_LS_KEY_ID`, `MM3_LS_APP_KEY`. Scope the application key to
that one bucket. `scripts/up.sh` reports whether replication is running and
whether the file sync completed a pass, including the audio object count and
byte total read back from the bucket — read those two lines after every
bring-up, since the app is healthy either way.

**Upgrading an existing deployment:** add the five secrets *before* the next
`scripts/up.sh`. Without them `restore` exits non-zero and nothing starts —
including the app — which is deliberate: the alternative is running with no
backup and no warning. Nothing needs migrating; replication starts from the
database as it is.

`MM3_FILES_SYNC_INTERVAL` is read inside the `files-sync` container, so a shell
variable on the host does not reach it. To change it from the default of 900,
set it as a secret in the same Infisical environment.

Litestream adds two bookkeeping tables (`_litestream_seq`, `_litestream_lock`)
to `mm3.db`; the app ignores them.

**Keep automated cleanup away from volumes.** A cleanup job that prunes
"unused" volumes deletes this one whenever the stack happens to be stopped —
after a reboot, for example. This is exactly how the data was lost on
2026-09-29. Do not run `docker system prune --volumes` or `docker volume prune`
on this host, and keep volume pruning disabled in any scheduled cleaner.

---

## Authentication & Administration

Every route other than `/login`, `/register`, `/logout`, `/healthz`, `/static/`, `/favicon.ico`, and the signed-cover route below requires an approved session. There is no anonymous access to generation, history, audio, or the admin dashboard. Sessions expire after 7 days, and the account's status is re-resolved from the database on every request.

The one public route that serves content is `GET /signed/{token}`, which exists because the RunPod worker has no session and must be able to fetch a cover's recording. **The token is the whole of its authorisation** — 32 random bytes, stored only as a SHA-256 hash, single-purpose, expiring in two hours, and answering an indistinguishable `404` to anything unknown, lapsed or malformed. It is scoped to that single pattern; `/audio/{id}` remains session-only, and there is a test asserting it.

### The administrator account

The administrator is **not** a database record. It is a pair of Infisical secrets read at startup:

| Secret | Meaning |
|---|---|
| `ADMIN_USER` | The administrator's login name. |
| `ADMIN_PASSWORD` | The administrator's password, compared in constant time. |

Both must be set in the Infisical project (`dev` environment) alongside `RUNPOD_*` and `LLM_*`; the entrypoint injects them with `infisical run`. They are never written to SQLite, never logged, and have **no default** — if either is blank, administrator sign-in is disabled outright rather than falling back to a guessable credential. Registration and the rest of the app keep working, which is exactly why the failure is easy to miss: new users pile up in `pending` with nobody able to approve them.

Recovering from that state means setting both secrets in Infisical and restarting the container. There is no CLI, no bootstrap flag, and no self-service escape hatch.

Every restart signs the administrator out. Changing or removing these secrets only takes effect after a restart, so ending the administrator's sessions at startup is what stops an old session from keeping admin rights after the password is changed. Users' sessions are not affected.

### First sign-in

1. Open `https://<your-host>/login`.
2. Sign in with `ADMIN_USER` / `ADMIN_PASSWORD`. The **Admin** tab appears in the nav.
3. Have your users open `/register` and request accounts. Registration never issues a session — a new account is created with status `pending` and is told so.
4. Approve them from `/admin`. The nav badge shows how many requests are waiting.

A signup cannot claim the `ADMIN_USER` name; that registration is refused.

### What an administrator can do

| Action | Effect |
|---|---|
| **Approve User** | Moves a `pending` (or `disabled`) account to `approved`. Idempotent. |
| **Disable User** | Moves an account to `disabled` **and revokes its live sessions in the same transaction** — the user is signed out immediately, not at cookie expiry. Reversible by approving again. |
| **Delete User** | Permanently removes the account, its sessions, its jobs, its songs, its cover recordings, and the files behind all of them. **Not reversible**, and the songs are destroyed rather than reassigned. |

Deletion is one transaction for the database rows, and the files are unlinked afterwards — an unlink cannot join the transaction, and a leftover file is recoverable garbage where a row pointing at a missing file is not.

Administrators additionally may read, rename, un-share, and delete **any** song via its URL, and their `Access` lifts the ownership predicate on every scoped store query. They do **not** get a catalogue view: an administrator's *My Songs* is deliberately their own library, not everyone's.

Three guards are deliberate and will refuse you:

- An administrator cannot disable or delete **their own** account.
- The store refuses any change that would leave the database with **no approved administrator**.
- The configured (Infisical) administrator has no `users` row, so admin actions aimed at it are refused with an explanatory notice.

### Known limitation — no role promotion

There is no endpoint that grants the `admin` role to a database account. `role` is `user` for every registered account, so the configured Infisical administrator is the only working administrator. Creating a second one currently means writing the `users` row directly. The last-administrator guard is already implemented and tested ahead of that.

---

## Upgrading from the single-user release

The migration is automatic and idempotent — `store.Open` runs it on start, guarding every `ALTER TABLE` with a `pragma_table_info` probe.

Two things an operator should know:

1. **Pre-existing jobs and songs are assigned `user_id = 'legacy'`** and remain `is_public = 0`. `legacy` is deliberately **not** a `users` row, so nobody can log in as it and no personal library will ever show those songs. They are reachable only by an administrator who already knows a song's id, via `/songs/{id}`. If you want your old library back in a real account, re-own the rows yourself after the first migration has run:

   ```sql
   -- <new-owner-id> is the `id` from the users table for the account
   -- that should own the pre-multi-user library.
   UPDATE songs SET user_id = '<new-owner-id>' WHERE user_id = 'legacy';
   UPDATE jobs  SET user_id = '<new-owner-id>' WHERE user_id = 'legacy';
   ```

   Leaving them as `legacy` is a supported outcome — they simply stay invisible. Deleting them (`DELETE FROM songs WHERE user_id = 'legacy'`) is the third option; remember to unlink the corresponding files under `MM3_AUDIO_DIR`, which no `DELETE` will do for you.

2. **Every existing session is invalidated.** An earlier revision keyed the `sessions` table by the raw bearer token; the migration drops and rebuilds that table rather than migrating replayable rows. Users sign in again once. No user, job, or song data is touched.

---

## Adding optional engines

Also automatic, and also additive. The engine and mode columns arrive with defaults that state what the existing rows already mean — every job recorded before them was a MiniMax create, because that was the only engine and the only mode. No backfill, and nothing to re-run.

Adding YuE2 or Flash does not rewrite existing songs. For Flash, provide all three `ACE_MUSIC_*` secrets below through the existing Infisical environment and restart the updated application. Do not use the queue endpoint URL or the shared MiniMax key as a fallback.

The two queue endpoints run under one RunPod account, and **the existing `RUNPOD_API_KEY` covers both** — there is nothing extra to configure beyond adding the endpoint URL. `YUE2_RUNPOD_API_KEY` exists only as an escape hatch: RunPod can scope a key to named endpoints, so if yours ever cannot reach YuE2 it answers `403` for that endpoint alone while continuing to work for MiniMax, and a key set here takes precedence.

---

## API Reference

Access is enforced by one middleware wrapping the entire mux: anything not listed as **Public** below requires an approved session, and anything under `/admin` additionally requires administrator privilege. State-changing requests are also origin-checked. Beyond the credential endpoints, `/jobs` accepts at most 6 generations per hour per IP and `/assistant` with `/assistant/style` at most 20 requests per day per IP between them — both answered with `429 Too Many Requests` and a `Retry-After` header.

| Endpoint | Method | Access | Description |
|---|---|---|---|
| `GET /healthz` | `GET` | Public | Healthcheck endpoint — HTTP 200 with body `ok`, probed by the Docker `HEALTHCHECK`. Returns healthy even when administrator login is disabled. |
| `GET /login` | `GET` | Public | Sign-in page. |
| `POST /login` | `POST` | Public | Verify credentials and issue a session. Rate limited (10 / 15 min / IP). |
| `GET /register` | `GET` | Public | Account request page. |
| `POST /register` | `POST` | Public | Create a `pending` account. Never issues a session. Rate limited (5 / hour / IP). |
| `POST /logout` | `POST` | Public | Revoke the presented session server-side and clear the cookie. |
| `GET /static/` | `GET` | Public | Static assets, including the favicons under `/static/favicon/`. |
| `GET /favicon.ico` | `GET` | Public | Allowlisted but unregistered, so a browser's automatic probe gets a plain `404` rather than a redirect to `/login`. |
| `GET /signed/{token}` | `GET` | Public (signed) | Serves one cover recording to a holder of a valid link. The RunPod worker has no session, so **the token is the entire authorisation** — 32 random bytes, stored only as a SHA-256 hash, single-purpose, expiring in two hours. Unknown, lapsed and malformed tokens all answer the same `404`, so it cannot be used to probe which exist. Scoped to this one pattern: the owner-scoped `/audio/{id}` stays session-only. |
| `GET /` | `GET` | Authenticated | Web console homepage with engine selector, generation form &amp; assistant panel. |
| `POST /assistant` | `POST` | Authenticated | AI assistant proxy, using the selected engine's prompt and reply format. |
| `POST /assistant/style` | `POST` | Authenticated | Style editor: rewrites only the style for the chosen engine, returning `{"style": …}`. |
| `POST /jobs` | `POST` | Authenticated | Use `engine=ace_music_v1_flash` and the Flash operation as `mode`, or queue a create job (default) or a standalone `mode=cover` job when `engine=yue2` is available. Cover requires one multipart `source_upload` and a style; optional lyrics/title/seed and `style_strength` (balanced default). No library song ID required. |
| `POST /lyrics/lookup` | `POST` | Authenticated | Opt-in lookup with multipart `source_upload` and `find_lyrics=1`. Returns candidate recording metadata and editable lyrics, never a GPU job. Rate limited to 20/day/account. |
| `GET /jobs/{id}` | `GET` | Owner / Admin | htmx polling endpoint returning job status or player HTML. |
| `GET /history` | `GET` | Authenticated | Partitioned library: *My Songs* and *Community Songs*, each paged independently (`?mine=`, `?public=`). |
| `GET /history/personal` | `GET` | Authenticated | htmx fragment for the caller's own songs (`?page=`). |
| `GET /history/public` | `GET` | Authenticated | htmx fragment for the community library (`?page=`). |
| `GET /songs/{id}` | `GET` | Owner / Shared / Admin | Playback detail page with lyrics, caption, seed, score metadata, history navigation, and — for the owner — *Edit in generator*, plus the Edit and Cover panels where the song's engine supports them. |
| `POST /songs/{id}/edit` | `POST` | Owner | Re-render a YuE2 song from its stored score with a new arrangement, tempo or words. Blank fields fall back to the song's own, so a tempo-only edit does not blank the lyrics. Optional `style_strength` (`off` default, `balanced`, `strong`) and `new_seed`. Queues a **new** song and records `mode=edit` with its source. |
| `POST /songs/{id}/cover` | `POST` | Owner | Re-style a recording with YuE2's cover mode. Accepts a pasted `source_url`, a multipart `source_upload`, or neither — in which case the song itself is the recording. Optional `style_strength` (`balanced` default, `off`, `strong`) and `new_seed`. An unrecognised strength is a `400`. Queues a job with `mode=cover`. |
| `POST /songs/{id}/toggle-public` | `POST` | Owner / Admin | Set sharing explicitly — send `public=1` or `public=0`. Not a blind flip. |
| `POST /songs/{id}/title` | `POST` | Owner / Admin | Update song title from the library. |
| `DELETE /songs/{id}` | `DELETE` | Owner / Admin | Delete song, purge records and audio. Successful htmx list deletion refreshes both partitions to remove duplicate shared-song rows. Missing/forbidden IDs remain identical `404`s; htmx redirects to History so stale pages recover. |
| `GET /audio/{id}` | `GET` | Owner / Shared / Admin | Play M4A, Flash MP3 or legacy WAV. Score-only entries have no audio route. |
| `/flash/score` | `POST` | Authenticated | Preview notation edits or validate with Flash. |
| `/flash/active` | `GET` | Owner | Retrieve active and recoverable Flash jobs. |
| `/flash/jobs/{id}` | `GET`, `POST` | Owner | Progress, optional preview frames and take controls. POST `action=delete` removes a non-running Flash run, its saved songs and stored files. |
| `/songs/{id}/file/{format}` | `GET` | Owner / Shared / Admin | Download `flac` or `abc`; `json` metadata is restricted to owner/admin. |
| `GET /admin` | `GET` | Admin | User administration dashboard with pending-request badge. |
| `POST /admin/users/{id}/approve` | `POST` | Admin | Approve an account. |
| `POST /admin/users/{id}/disable` | `POST` | Admin | Disable an account and revoke its sessions. |
| `POST /admin/users/{id}/delete` | `POST` | Admin | Delete an account, its songs, and its audio. |

A refusal on an unauthorised song id is a plain `404` — identical to a song that does not exist — so these endpoints cannot be used to discover which ids are real.

---

## Configuration

Values marked *(Infisical)* have no default. They are stored in the Infisical project and injected into the container's environment by `infisical run` at start — never in `docker-compose.yml`, never in the image, never in this repository.

| Environment Variable | Default Value | Description |
|---|---|---|
| `MM3_ADDR` | `:8080` | Server listen address. |
| `MM3_PUBLIC_URL` | *(unset)* | Optional canonical external origin, trusted as a same-origin source for state-changing requests behind the reverse proxy. Unset, a same-origin write must present this request's own Host — which any correctly forwarded proxy already does. Bring-up loads it automatically from the operator's local `~/.config/mm3-web-infisical/infisical.env`; set it there rather than in any tracked file. |
| `MM3_CLIENT_IP_HEADER` | `CF-Connecting-IP` in compose; unset otherwise | Header the rate limits read the visitor's address from. Behind the proxy every request comes from the proxy, so without it the whole site shares one login and generation budget. Name only a header the proxy in front overwrites; if the proxy host is reachable without going through Cloudflare, clients can set this header themselves and dodge the limits. |
| `MM3_WEB_DIR` | `/app/web` | Directory containing web templates and static assets. |
| `MM3_DB_PATH` | `/data/mm3.db` | SQLite database file path. |
| `MM3_AUDIO_DIR` | `/data/audio` | Output directory for audio M4A files. |
| `MM3_MAX_IN_FLIGHT` | `2` | Global concurrent job limit. |
| `LLM_BASE_URL` | *(Infisical)* | OpenAI-compatible LLM gateway URL. |
| `LLM_API_KEY` | *(Infisical)* | LLM authorization key. |
| `LLM_MODEL_ID` | *(Infisical)* | LLM model ID (e.g. `deepseek-v4-flash`). |
| `LLM_THINKING` | `disabled` | LLM thinking mode (`disabled`, `enabled`, `off`). |
| `LLM_REASONING_EFFORT` | `none` | LLM reasoning effort (`none`, `low`, `medium`, `high`). |
| `RUNPOD_ENDPOINT` | *(Infisical)* | MiniMax RunPod serverless endpoint URL. |
| `RUNPOD_API_KEY` | *(Infisical)* | RunPod authorization key. Both endpoints run under one RunPod account, so this one key covers both. |
| `ACE_MUSIC_RUNPOD_ENDPOINT` | *(Infisical)* | Flash endpoint **ID** (e.g. `abcdef123456`) or its RunPod URL `https://<id>.api.runpod.ai`; either form is accepted and the direct client uses the ID. |
| `ACE_MUSIC_RUNPOD_API` | *(Infisical)* | RunPod bearer key for Flash. |
| `ACE_MUSIC_API_KEY` | *(Infisical)* | Must match the worker’s `ACE_API_KEY` (at least 32 characters). |
| `YUE2_RUNPOD_ENDPOINT` | *(Infisical)* | YuE2 RunPod serverless endpoint URL. Unset hides YuE2. |
| `YUE2_RUNPOD_API_KEY` | *(Infisical)* | Optional, and normally unnecessary — `RUNPOD_API_KEY` covers both endpoints. Set it only if your key is scoped to named endpoints and cannot reach YuE2; that shows up as a `403` for the YuE2 endpoint alone. Set, it takes precedence. |
| `MM3_ACOUSTID_API_KEY` | *(Infisical, optional)* | Registered AcoustID application key for non-commercial, opt-in lyrics lookup. Missing key disables lookup only; never exposed to browsers/logs. |
| `ADMIN_USER` | *(Infisical)* | **Required.** Static administrator login name. Blank disables administrator sign-in — see [Authentication & Administration](#authentication--administration). |
| `ADMIN_PASSWORD` | *(Infisical)* | **Required.** Static administrator password, compared in constant time. Blank disables administrator sign-in. |
| `MM3_LS_BUCKET` | *(Infisical)* | **Required.** Bucket holding the backup: `mm3/db` (Litestream) and `mm3/files` (audio and uploads). |
| `MM3_LS_ENDPOINT` | *(Infisical)* | **Required.** S3 API endpoint URL of the bucket's provider. |
| `MM3_LS_REGION` | *(Infisical)* | **Required.** The bucket's region. |
| `MM3_LS_KEY_ID` | *(Infisical)* | **Required.** Application key ID. Scope the key to the one bucket. |
| `MM3_LS_APP_KEY` | *(Infisical)* | **Required.** Application key secret. |
| `MM3_FILES_SYNC_INTERVAL` | `900` | Seconds between audio/upload sync passes. Read by the `files-sync` container, so set it in Infisical, not the host shell. |

> ⚠️ The five `MM3_LS_*` secrets are the opposite: their absence stops the stack from starting at all. See [Backup & Restore](#backup--restore).

> ⚠️ `ADMIN_USER` and `ADMIN_PASSWORD` are the two secrets whose absence does **not** break the health check. A deploy missing them starts, serves, accepts registrations, and reports healthy — with no way to approve anyone. Confirm `admin_login=true` in the `config loaded` log line after every deploy.

---

## Development

### Run Unit & Integration Tests
```bash
go test -race ./...
```

`-race` is the supported invocation: the suite exercises the real handler stack with concurrent browser-like sessions, and the store's single-writer assumption is only meaningfully checked under the detector.

### Build Binary
```bash
go build ./...
```

### Live probes — they spend real GPU time

Some behaviour can only be checked against the running system: that the endpoint accepts the request this app builds, that the worker can fetch a signed link, that a cover actually completes. Those probes live behind a `//go:build live` tag, so `go test ./...` cannot reach them and cannot cost anything by accident.

They read the real endpoint from the environment and expect to run **inside the app container**, where the database, the data volume and the injected secrets all are:

```bash
CGO_ENABLED=0 go test -tags live -c -o /tmp/probe.test ./internal/worker
docker compose run --rm --no-deps -T -v /tmp:/probe:ro app /probe/probe.test -test.run TestLive -test.v
```

`TestLiveYuE2Transpose` renders one stored song twice, once with only `K:` changed and once fully transposed, and writes the audio and scores to `/probe-out`. Give it a writable host folder and a longer timeout: add `-v /tmp/mm3-transpose:/probe-out` and `-test.timeout 80m` (the host folder must be `chmod 777`, because the container runs as a non-root user). `PROBE_SONG_ID` and `PROBE_SEMITONES` choose the song and the shift.

`PROBE_RUNPOD_API_KEY`, when set, takes precedence over `RUNPOD_API_KEY` — so a throwaway credential can be used for one run without touching Infisical, and without relying on `-e`, which `infisical run` overwrites with its own value.

### Deleting one account from the command line

`cmd/probeclean` deletes a single account through the same `store.DeleteUser` path the admin screen uses, rather than a hand-written SQL script that could drift from it. It is **dry by default**:

```bash
go run ./cmd/probeclean -db /data/mm3.db -user <username>           # what would go
go run ./cmd/probeclean -db /data/mm3.db -user <username> -apply    # delete
```

### Design assets — read-only

Three files at the repository root are **prototype design inputs, not descriptions of the running app**, and are deliberately never edited:

| File | What it is |
|---|---|
| `DESIGN.md` | The OUTBOARD design system — colour tokens, type scale, component and motion rules. Its palette, typography, and accessibility rules are live and honoured by `web/static/input.css`. Its §3 *Layout* and §4 *Components* sketches describe the standalone mock-up, not the shipped pages, and predate both the real backend and multi-user. |
| `index-dark.html`, `index-light.html` | The self-contained static mock-ups that `DESIGN.md` describes. They have no backend, no accounts, and no htmx — they are the visual reference the Tailwind build was derived from. |

Nothing serves them and nothing keeps them in sync with `web/templates/`; treat any disagreement between them and the templates as the mock-up being older, and change the templates. If you want a design change, change `web/static/input.css` and the templates, not these files.

---

## License

Copyright © 2026 sruckh. All rights reserved.
