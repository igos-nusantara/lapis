---
id: 01MATTQJEZX2RBEQVKZEKW6NTT
kind: convention
title: Periodic session syncs log a repeated failure once, then at debug level
about:
- internal/session/**
links: []
supersedes: []
by:
  agent: a6
  task: gamepad-enosys-spam
  branch: main
created: 2026-12-27T04:04:24Z
---

session.syncGamepads runs on every periodic tick. It warns only when the error text changes and logs at info when it recovers, so the journal isn't spammed. Follow the same pattern for other per-tick calls.
