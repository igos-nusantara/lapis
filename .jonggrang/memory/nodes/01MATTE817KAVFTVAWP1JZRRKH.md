---
id: 01MATTE817KAVFTVAWP1JZRRKH
kind: gotcha
title: lapis picks a virtio_gpu render node without virgl; SurfaceFlinger then crash-loops
about:
- internal/gpu/**
- test/e2e/**
links: []
supersedes: []
by:
  agent: a5
  task: igos-vm-smoke
  branch: main
created: 2026-12-27T03:59:18Z
---

In QEMU with -vga virtio (no virgl) /dev/dri/renderD128 exists, gpu.RenderNode picks it, minigbm can't allocate and SurfaceFlinger aborts 'output buffer not gpu writeable'; Android never finishes booting, while doctor says gpu OK. VMs need -vga std (no render node, so software rendering) or virgl.
