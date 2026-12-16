---
title: Flash live preview stuttered because polled chunks were scheduled non-contiguously
author: Sruckh
date: 2026-12-16
branch: main
cost: { minutes: 11, tokens: 132820 }
id: l-503af616
scope: repo
status: active
src: agent
touches:
  - internal/worker/flash.go
  - internal/worker/flash_test.go
  - scripts/test-flash.cjs
  - web/static/flash.js
  - stages/10-ace-music-flash/output/ace-music-flash.md
  - internal/server/ace_jobs.go
---

## Decided
Decoded PCM chunks go into a queue; a pump schedules them back-to-back on the AudioContext timeline with a 200 ms lead and 5 s lookahead. The server keeps 60 s of preview and returns at most 4 s per poll, and the browser polls every 250 ms while listening.

## Tried and ruled out
Scheduling each chunk at `max(next, currentTime + 0.08)` per poll and skipping chunks ahead of an 8 s lookahead while still advancing the download cursor. Because arrivals are bursty relative to real time, this produced audible stops and permanently skipped audio; the old 8 s server buffer could also evict chunks between polls.

## Watch out
Never advance the client `after` cursor past audio that was dropped; queue it instead. When changing preview buffer sizes, check both `previewKeepFrames` and `previewResponseFrames` in `internal/worker/flash.go`.

In the code:
- web/static/flash.js: flashPlayer() pump/scheduling, poll interval
- internal/worker/flash.go: previewKeepFrames, previewMaxChunks, previewResponseFrames, Snapshot
- scripts/test-flash.cjs, internal/worker/flash_test.go
