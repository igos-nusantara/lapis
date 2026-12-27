---
id: 01MATSSJ9VNW7V9VJ7Y5XBB8MY
kind: gotcha
title: wlproxy drops set_window_geometry the compositor already has (onServer); sent is the computed app geometry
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

c.onServer is what the compositor last received (incl. pass-through display-sized geometry); c.sent is the app's layer extent used by fire() as 'cur'. A request returning nil from setGeometry drops the client's message on purpose.
