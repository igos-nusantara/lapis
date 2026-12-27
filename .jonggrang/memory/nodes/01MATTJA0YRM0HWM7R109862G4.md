---
id: 01MATTJA0YRM0HWM7R109862G4
kind: convention
title: 'Control requests carry files as SCM_RIGHTS, never paths: control.CallWithFile / readRequest'
about:
- internal/control/**
- internal/api/**
- cmd/lapis/main.go
links: []
supersedes: []
by:
  agent: a3
  task: install-apk-fd
  branch: main
created: 2026-12-27T04:01:31Z
---

A request is one JSON line; at most one fd travels with it (internal/control/fd.go). handle() gets it as `file`. Use this for any op that needs a user file: root must not open user-named paths, and lapis-control has PrivateTmp=yes.
