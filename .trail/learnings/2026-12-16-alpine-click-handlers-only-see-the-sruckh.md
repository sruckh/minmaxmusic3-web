---
title: "Alpine click handlers only see the button as , not the component root"
author: Sruckh
date: 2026-12-16
branch: main
cost: { minutes: 17, tokens: 162774 }
id: l-c70899a6
scope: repo
status: active
src: agent
touches:
  - README.md
  - internal/llm/ace.go
  - internal/llm/ace_test.go
  - internal/llm/llm.go
  - internal/server/assistant_engine_test.go
  - internal/server/server.go
  - internal/server/stub_test.go
  - scripts/test-assistant.cjs
  - scripts/test-flash.cjs
  - shared/llm-assistant-system-prompt-ace.md
---

## Decided
Capture the card element from `x-init` via `watchTake(id, $el)` in both Flash monitors and remove that stored card when delete succeeds.

## Tried and ruled out
Using `this.$el.remove()` inside the click handler. In Alpine 3, `$el` in an event handler is the element that fired (the Delete button), so the server deleted the job but the card stayed on the Generate page until navigation.

## Watch out
Any Alpine handler that removes or mutates "its own component" should pass the root from `x-init` or use `$root`, never handler `$el`. A JS unit check (`scripts/test-flash.cjs`) reproduces this by setting `$el` to a separate button stub.

In the code:
- web/static/flash.js: flashJob().watchTake(id, root), control('delete')
- web/templates/job.html, web/templates/ace-job.html: x-init="watchTake(..., $el)"
