---
id: 01MATRW9PA78AJ9H9T8K0TH9J5
kind: fact
title: Extras' props reach Android via lapis.toml [properties], rewritten to android.prop on each container start
about:
- internal/extras/**
- internal/props/**
links: []
supersedes: []
by:
  agent: a5
  task: arm-abi-hint
  branch: main
created: 2026-12-27T03:32:01Z
---

extras.Install writes ro.product.cpu.abilist etc. into cfg.Properties; container Prepare calls props.Base which copies them into the prop file bound at compat.PropFile. So they apply after `lapis restart` (user unit, no sudo); nothing to do in props.
