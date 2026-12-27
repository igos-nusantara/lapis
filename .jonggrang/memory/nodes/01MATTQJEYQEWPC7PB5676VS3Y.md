---
id: 01MATTQJEYQEWPC7PB5676VS3Y
kind: gotcha
title: openat2 returns ENOSYS inside lapis-control (systemd RestrictSUIDSGID=yes)
about:
- internal/control/**
- internal/units/**
- internal/container/**
links: []
supersedes: []
by:
  agent: a6
  task: gamepad-enosys-spam
  branch: main
created: 2026-12-27T04:04:24Z
---

systemd's RestrictSUIDSGID seccomp filter answers openat2 with ENOSYS, since it can't read the mode inside struct open_how. Go has no libc fallback. In control (and anything run from it), use openat with O_NOFOLLOW per path component, not unix.Openat2. Repro: sudo systemd-run --wait --pipe -p RestrictSUIDSGID=yes <bin>.
