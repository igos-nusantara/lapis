---
id: 01MATRVJT6RNZQ9P94DC1WR2B8
kind: gotcha
title: selinux package is untested on a real SELinux host
about:
- internal/selinux/**
links: []
supersedes: []
by:
  agent: a3
  task: selinux-binder
  branch: main
created: 2026-12-27T03:31:38Z
---

It was tested only against a fake selinuxfs. If Fedora users still see binder AVCs, check first that the compute_av query works and that semodule can run from the unit's domain. The e2e VM is Arch, which has no SELinux.
