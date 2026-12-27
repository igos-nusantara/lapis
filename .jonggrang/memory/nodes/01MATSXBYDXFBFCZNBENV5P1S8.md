---
id: 01MATSXBYDXFBFCZNBENV5P1S8
kind: gotcha
title: 'wlproxy: any dedupe in setGeometry must still schedule the pending resize when c.sent changes'
about:
- internal/wlproxy/**
links: []
supersedes: []
by:
  agent: a3
  task: wlproxy-resize-loop
  branch: main
created: 2026-12-27T03:50:05Z
---

fire() returns without acting while c.sent is unknown and relies on the next geometry change to call schedule(). If schedule is tied to the wire send (onServer), a configure sent before the first buffer is lost when the first layer extent equals the pass-through geometry. Tests for this must sleep > resizeDelay after the configure, or the configure's own timer hides the bug.
