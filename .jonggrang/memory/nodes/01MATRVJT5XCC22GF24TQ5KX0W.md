---
id: 01MATRVJT5XCC22GF24TQ5KX0W
kind: decision
title: 'SELinux binder fix: CIL module ''lapis'' loaded on demand from container prepare (internal/selinux)'
about:
- internal/selinux/**
- internal/container/lifecycle.go
- internal/units/units.go
- internal/doctor/**
links: []
supersedes: []
by:
  agent: a3
  task: selinux-binder
  branch: main
created: 2026-12-27T03:31:38Z
---

The container domain (unconfined_service_t on Fedora) lacks binder perms. selinux.Ensure checks the loaded policy through /sys/fs/selinux/access and runs semodule -i only when binder is denied. It is called from container.Prepare (every start, so packages need no postinstall) and units.Install; units.Uninstall calls Remove. Hosts without SELinux run nothing.
