---
id: 01MATSSFN9ZN1RM66XMYJACY08
kind: fact
title: 'vm.sh start bootstraps test/e2e/work: image build, id_e2e key, Arch cloud image download'
about:
- test/e2e/vm.sh
- test/e2e/Containerfile
links: []
supersedes: []
by:
  agent: a4
  task: e2e-docker-engine
  branch: main
created: 2026-12-27T03:47:58Z
---

It builds the image from stdin with no context (work/ holds ~1 GB of qcow2 files), so the Containerfile must not use COPY. Delete work/disk.qcow2 for a fresh guest. The Arch cloud kernel (7.3.x) has binder built in.
