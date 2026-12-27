---
id: 01MATSSJ9T44N9GKB70CXRFCV9
kind: decision
title: wlproxy models wl_surface/subsurface double-buffering; layer state only counts after commits
about:
- internal/wlproxy/**
links: []
supersedes: []
by:
  agent: a3
  task: wlproxy-resize-loop
  branch: main
created: 2026-12-27T03:48:00Z
---

attach and wp_viewport.set_destination apply on the surface's own commit (cached until the parent's commit for synchronized subsurfaces, the default); wl_subsurface.set_position applies on the parent's commit. bounds() uses committed state and skips layers without a buffer (null attach = hidden). Tests must attach+commit the layer and commit the window surface (10) before geometry is known; see window()/layer() helpers in proxy_test.go.
