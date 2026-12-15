---
title: Recover Flash variations by child and guard against expired replays
author: Sruckh
date: 2026-12-15
branch: main
cost: { minutes: 49, tokens: 230689 }
id: l-07d0dfc0
scope: repo
status: active
src: agent
touches:
  - stages/10-ace-music-flash/CONTEXT.md
  - CONTEXT.md
  - internal/config/config.go
  - internal/ace/client.go
  - internal/store/store.go
  - internal/store/ace.go
  - internal/worker/worker.go
  - internal/worker/flash.go
  - internal/worker/flash_files.go
  - internal/server/ace.go
---

## Decided
Treat a batch as a local grouping, never as a remote ticket. Before continuing a paused batch, verify that the completed children still exist remotely. A saved local song does not prove a repeat will be free.

## Tried and ruled out
The worker implementation has no parent record. Polling the parent cannot distinguish an interrupted stream from a missing batch. Replaying after retention expires can regenerate and charge for already saved audio.

## Watch out
In the code: internal/worker/flash.go and internal/store/ace.go. Reconcile /v1/jobs/{child}/result with the original owner, resume the paused child alone, then reuse the unchanged variations input. Never retry under a fresh ID automatically.
