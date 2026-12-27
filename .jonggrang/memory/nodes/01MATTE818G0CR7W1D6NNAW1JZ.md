---
id: 01MATTE818G0CR7W1D6NNAW1JZ
kind: gotcha
title: 'lapis app install cannot read files in /tmp: lapis-control has PrivateTmp=yes'
about:
- internal/control/**
- internal/units/**
- test/e2e/**
links: []
supersedes: []
by:
  agent: a5
  task: igos-vm-smoke
  branch: main
created: 2026-12-27T03:59:18Z
---

The control service opens the APK path itself, so /tmp paths give 'no such file or directory'. Put test APKs under the user's home.
