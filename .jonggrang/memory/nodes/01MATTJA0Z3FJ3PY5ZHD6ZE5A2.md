---
id: 01MATTJA0Z3FJ3PY5ZHD6ZE5A2
kind: retracted
title: lapis app install now works with files in /tmp (APK passed as fd)
about:
- internal/control/**
- internal/units/**
- test/e2e/**
links: []
supersedes:
- 01MATTE818G0CR7W1D6NNAW1JZ
by:
  agent: a3
  task: install-apk-fd
  branch: main
created: 2026-12-27T04:01:31Z
---

The CLI opens the APK and passes the fd, so the PrivateTmp gotcha no longer applies.
