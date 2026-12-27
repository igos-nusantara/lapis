---
id: 01MATTE8194BPVJN4S0RXQ8SPS
kind: fact
title: 'IGOS Nusantara 26 live ISO: sshd on, igos has an empty password, Bayu DM autologin via /etc/bayu-dm.conf'
about:
- test/e2e/igos-vm.sh
links: []
supersedes: []
by:
  agent: a5
  task: igos-vm-smoke
  branch: main
created: 2026-12-27T03:59:18Z
---

Inject a root SSH key via -smbios type=11 io.systemd.credential.binary:ssh.authorized_keys.root. Autologin: [Autologin] User=igos Session=bayu-wayland. The distro ships a lapis-session drop-in (bayu-store.conf), so Android starts at login. The live boot passes selinux=0, the overlay root is 1.2G (mount a disk at /var/lib/lapis), and `install` is a dnf alias in root's shell. See test/e2e/igos-vm.sh.
