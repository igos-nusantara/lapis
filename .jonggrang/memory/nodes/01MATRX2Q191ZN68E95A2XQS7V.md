---
id: 01MATRX2Q191ZN68E95A2XQS7V
kind: fact
title: 'Display glitches vs Waydroid: set full_size_windows = true to bypass wlproxy and isolate it'
about:
- internal/wlproxy/**
links: []
supersedes: []
by:
  agent: a4
  task: gaming-display
  branch: main
created: 2026-12-27T03:32:27Z
---

Android's GPU props match Waydroid's (gbm/mesa/radeon) and the image's hwcomposer is the same, so a display difference from Waydroid points at wlproxy (the per-frame window geometry or the resize-on-configure path) or at maximized windows. LAPIS_WAYLAND_DEBUG=1 in the session logs configures. wlproxy's fire() has no guard against repeating a resize Android ignored last time, so a maximized fixed-aspect game could loop.
