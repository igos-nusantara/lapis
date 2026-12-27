---
id: 01MATSSFN8Y29NNPFSB6VT9F8K
kind: gotcha
title: e2e vm.sh on Docker runs the container as the caller (--user uid:gid --group-add kvm gid)
about:
- test/e2e/vm.sh
links: []
supersedes: []
by:
  agent: a4
  task: e2e-docker-engine
  branch: main
created: 2026-12-27T03:47:58Z
---

Docker runs container root as real root, which would leave root-owned files in test/e2e/work. Rootless podman maps root to the caller, so it needs no flags. A device added for Docker must also get its group via --group-add.
