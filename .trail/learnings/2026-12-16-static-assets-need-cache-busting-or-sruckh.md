---
title: Static assets need cache-busting or deploys reach browsers stale
author: Sruckh
date: 2026-12-16
branch: main
cost: { minutes: 10, tokens: 67019 }
id: l-a11e37fe
scope: repo
status: active
src: agent
touches:
  - README.md
  - internal/server/ace_jobs.go
  - internal/server/ace_test.go
  - internal/server/server.go
  - internal/store/ace.go
  - web/static/flash.js
  - web/templates/ace-job.html
  - web/templates/index.html
  - web/templates/layout.html
  - stages/10-ace-music-flash/output/ace-music-flash.md
---

## Decided
Serve `/static/` with `Cache-Control: no-cache` and append a content-hash query (`?v=<hash>`) to every asset URL through an `asset` template function.

## Tried and ruled out
Assuming a new image means users see new JS. The container had the updated Dismiss code, but the browser loaded a Cloudflare-cached `/static/flash.js` from before the deploy (`max-age=14400`, CF HIT, age 4210s), so the new button never appeared.

## Watch out
After deploying, check the live asset URL or `cf-cache-status` when a UI change seems missing. Any new `/static/` reference in a template must go through `asset` so it gets the hash.

In the code:
- internal/server/server.go: assetVersions(), `asset` template func, `/static/` handler
- web/templates/layout.html, web/templates/index.html: `{{asset "flash.js"}}` etc.
