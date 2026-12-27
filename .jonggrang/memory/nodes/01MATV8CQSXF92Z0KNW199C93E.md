---
id: 01MATV8CQSXF92Z0KNW199C93E
kind: decision
title: Render node selection probes the DRM driver via ioctl; 2D-only virtio_gpu falls back to software
about:
- internal/gpu/**
- internal/doctor/**
- internal/props/**
links: []
supersedes: []
by:
  agent: a5
  task: gpu-virtio-no3d
  branch: main
created: 2026-12-27T04:13:35Z
---

gpu.Select opens each /dev/dri/renderD*, uses DRM_IOCTL_VERSION for the driver name and VIRTGPU_GETPARAM(3D_FEATURES) only for virtio_gpu. sysfs device/uevent says virtio-pci for virtio GPUs (the DRM device's parent is the PCI device), so don't use it to detect virtio. Tests mock via the probe/listNodes vars.
