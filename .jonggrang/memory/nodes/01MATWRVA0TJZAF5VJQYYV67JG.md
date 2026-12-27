---
id: 01MATWRVA0TJZAF5VJQYYV67JG
kind: gotcha
title: Fresh e2e VM disk needs provisioning; deploy.sh does it (packages, kernel reboot, lapis init GAPPS)
about:
- test/e2e/**
links: []
supersedes: []
by:
  agent: a4
  task: issues-e2e
  branch: main
created: 2026-12-27T04:40:03Z
---

vm.sh downloads a bare Arch cloud image. deploy.sh installs the test packages with pacman -Syu --needed, reboots if /usr/lib/modules/$(uname -r) vanished (binder can't load otherwise), and runs `lapis init -type GAPPS` when /var/lib/lapis/images/system.img is missing (`lapis install` creates the empty images dir, so test the files, not the dir). Add new tool deps of phase scripts to that pacman list.
