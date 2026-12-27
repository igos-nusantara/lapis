---
id: 01MATSSJ9WQCY8FWA0JMCT5517
kind: decision
title: 'wlproxy resize guard: declined size not re-asked for 10s; same size at most 3 times/minute (#11)'
about:
- internal/wlproxy/proxy.go
links: []
supersedes: []
by:
  agent: a3
  task: wlproxy-resize-loop
  branch: main
created: 2026-12-27T03:48:00Z
---

shouldAsk() records the last size asked per xdg_surface; 'honored' is set when the window geometry reaches it. A different want resets the record. Package var `now` is swappable in tests (fakeClock).
