---
id: 01MATRW9PBV9GC21GRBYEPHW6M
kind: convention
title: Suggest libhoudini (extras.DefaultTranslation) for ARM translation; libndk only as the AMD alternative
about:
- internal/extras/**
- internal/control/**
- internal/doctor/**
links: []
supersedes: []
by:
  agent: a5
  task: arm-abi-hint
  branch: main
created: 2026-12-27T03:32:01Z
---

libndk aborts on some apps (Tokopedia, see PLAN.md). Use extras.InstalledTranslation() to tell whether one is installed; control runs as root so it can read the manifests.
