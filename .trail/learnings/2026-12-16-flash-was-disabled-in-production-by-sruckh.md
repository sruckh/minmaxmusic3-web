---
title: Flash was disabled in production by an endpoint URL secret
author: Sruckh
date: 2026-12-16
branch: main
cost: { minutes: 37, tokens: 226311 }
id: l-a9bf47ea
scope: repo
status: active
src: agent
touches:
  - README.md
  - docker-compose.yml
  - internal/config/config.go
  - internal/config/config_test.go
  - internal/server/ace_jobs.go
  - internal/server/ace_test.go
  - internal/server/server.go
  - internal/store/ace.go
  - web/static/app.css
  - web/static/flash.js
---

## Decided
Accept both the bare RunPod endpoint ID and the full `https://<id>.api.runpod.ai` URL for `ACE_MUSIC_RUNPOD_ENDPOINT`, normalising to the ID before building the direct worker client.

## Tried and ruled out
Assuming the documented "ID, not a URL" contract matched the deployed secret. The live Infisical value is the full URL, so `AceEnabled()` rejected it and the engine option never rendered.

## Watch out
Check `docker logs mm3-app | grep "config loaded"` for `ace_enabled=true` to confirm Flash is actually offered. Tailwind v4 preflight strips native input chrome, so bare inputs inside `.ace-controls` need explicit surface/border styling; only `.input` fields were styled before.

In the code:
- internal/config/config.go: AceEndpointID(), AceEnabled()
- internal/server/server.go: Flash client BaseURL built from AceEndpointID()
- web/static/input.css: `.ace-controls :is(input[type=text], input[type=number], ...)`
