---
id: 01MATV8CQTJHWD6BVFDWWS7B6B
kind: fact
title: IGOS VM with IGOS_VGA=virtio now boots Android in software rendering
about:
- test/e2e/igos-vm.sh
- internal/gpu/**
links: []
supersedes:
- 01MATTE817KAVFTVAWP1JZRRKH
by:
  agent: a5
  task: gpu-virtio-no3d
  branch: main
created: 2026-12-27T04:13:35Z
---

Verified 2026-12-27: doctor WARNs 'virtio-gpu without 3D', sys.boot_completed=1, ro.hardware.gralloc=default. The igos-vm.sh header comment saying virtio crash-loops is outdated after gpu-virtio-no3d.
