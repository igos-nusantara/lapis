#!/bin/sh
# Boots the IGOS Nusantara live ISO in a throwaway QEMU/KVM VM to smoke-test
# lapis on it (issue #12's reporter runs IGOS Nusantara 26).
# Usage: test/e2e/igos-vm.sh start|stop|ssh [cmd...]|deploy|setup|smoke|status
#
# The ISO is only read. Everything else (disk, OVMF vars, key, logs) lives in
# test/e2e/work/igos/. The live image has sshd enabled but its user has an
# empty password, so a root SSH key is handed in as a systemd credential over
# SMBIOS (ssh.authorized_keys.root, installed by tmpfiles' provision.conf).
# The default -vga std has no render node, so Android renders in software.
# IGOS_VGA=virtio gives a virtio-gpu without virgl (no 3D): lapis detects it
# and falls back to software rendering too, Android boots, and `lapis
# doctor` warns "virtio-gpu without 3D".
# Needs /dev/kvm (via `sudo -g kvm` when the user is not in group kvm).
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
WORK=$HERE/work/igos
ISO=${IGOS_ISO:-$HOME/vm/ign/ign26-bayu-live-20261227-0102.iso}
PORT=${IGOS_SSH_PORT:-2223}
OVMF_CODE=${OVMF_CODE:-/usr/share/OVMF/OVMF_CODE_4M.fd}
OVMF_VARS=${OVMF_VARS:-/usr/share/OVMF/OVMF_VARS_4M.fd}
SSH="ssh -q -i $WORK/id_igos -p $PORT -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 root@127.0.0.1"

# free_vnc prints the first VNC display from 10 up nobody listens on.
free_vnc() {
  n=10
  while ss -ltn | awk '{print $4}' | grep -q ":$((5900 + n))\$"; do n=$((n + 1)); done
  echo "$n"
}

qemu() {
  if [ -w /dev/kvm ]; then "$@"; else sudo -g kvm "$@"; fi
}

case "${1:-}" in
start)
  [ -r "$ISO" ] || { echo "ISO not found: $ISO" >&2; exit 1; }
  mkdir -p "$WORK"
  [ -f "$WORK/id_igos" ] || ssh-keygen -q -t ed25519 -N '' -f "$WORK/id_igos"
  [ -f "$WORK/disk.qcow2" ] || qemu-img create -q -f qcow2 "$WORK/disk.qcow2" 40G
  [ -f "$WORK/vars.fd" ] || cp "$OVMF_VARS" "$WORK/vars.fd"
  key=$(base64 -w0 "$WORK/id_igos.pub")
  vnc=$(free_vnc)
  rm -f "$WORK/serial.log"
  # The live boot menu passes selinux=0. IGOS_SELINUX=1 boots the ISO's
  # kernel directly with SELinux on (permissive, as /etc/selinux/config of an
  # installed system says) to exercise lapis' selinux code paths.
  set --
  if [ "${IGOS_SELINUX:-}" = 1 ]; then
    if [ ! -f "$WORK/vmlinuz" ]; then
      mnt=$(mktemp -d)
      sudo mount -o loop,ro "$ISO" "$mnt"
      cp "$mnt/boot/vmlinuz" "$mnt/boot/initrd.img" "$WORK/"
      sudo umount "$mnt"
      rmdir "$mnt"
    fi
    label=$(blkid -o value -s LABEL "$ISO" 2>/dev/null || echo IGN26-BAYU)
    set -- -kernel "$WORK/vmlinuz" -initrd "$WORK/initrd.img" -append \
      "root=live:CDLABEL=$label rd.live.image rd.live.overlay.overlayfs=1 psi=1 selinux=1 enforcing=0 console=ttyS0"
  fi
  qemu qemu-system-x86_64 "$@" -name lapis-igos -enable-kvm -cpu host -machine q35 \
    -smp 4 -m 6G \
    -drive if=pflash,format=raw,readonly=on,file="$OVMF_CODE" \
    -drive if=pflash,format=raw,file="$WORK/vars.fd" \
    -drive file="$WORK/disk.qcow2",if=virtio,discard=unmap \
    -drive file="$ISO",media=cdrom,readonly=on \
    -boot order=d \
    -smbios type=11,value=io.systemd.credential.binary:ssh.authorized_keys.root="$key" \
    -nic user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:"$PORT"-:22 \
    -vga "${IGOS_VGA:-std}" -display vnc=127.0.0.1:"$vnc" \
    -serial file:"$WORK/serial.log" -monitor none \
    -pidfile "$WORK/qemu.pid" -daemonize
  echo "VNC 127.0.0.1:$vnc (port $((5900 + vnc))); waiting for SSH on $PORT..."
  for _ in $(seq 120); do
    $SSH true 2>/dev/null && { echo "SSH up"; exit 0; }
    sleep 3
  done
  echo "SSH did not come up; see VNC display :$vnc" >&2
  exit 1
  ;;
stop)
  $SSH 'systemctl poweroff' >/dev/null 2>&1 || true
  pid=$(cat "$WORK/qemu.pid" 2>/dev/null || true)
  if [ -n "$pid" ]; then
    for _ in $(seq 60); do kill -0 "$pid" 2>/dev/null || break; sleep 1; done
    kill "$pid" 2>/dev/null || sudo kill "$pid" 2>/dev/null || true
  fi
  rm -f "$WORK/qemu.pid"
  ;;
status)
  pid=$(cat "$WORK/qemu.pid" 2>/dev/null || true)
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then echo "running (pid $pid)"; else echo stopped; fi
  ;;
ssh) shift; exec $SSH "$@" ;;
deploy)
  (cd "$ROOT" && CGO_ENABLED=0 go build -o bin/lapis ./cmd/lapis)
  $SSH 'cat > /usr/local/bin/lapis && chmod 755 /usr/local/bin/lapis' < "$ROOT/bin/lapis"
  ;;
setup)
  # The live session forgets everything on reboot: put /var/lib/lapis on the
  # VM disk (formatted on first use, images survive restarts), install the
  # units and log igos into the Bayu desktop, whose bayu-store drop-in starts
  # lapis-session.
  $SSH 'set -e
    blkid /dev/vda >/dev/null 2>&1 || mkfs.ext4 -q /dev/vda
    mkdir -p /var/lib/lapis
    mountpoint -q /var/lib/lapis || mount /dev/vda /var/lib/lapis
    lapis install
    printf "[Autologin]\nUser=igos\nSession=bayu-wayland\n" > /etc/bayu-dm.conf
    systemctl restart bayu-dm'
  ;;
smoke)
  # Report-only: shows what works on the live session, never fails early.
  $SSH 'set -x; head -3 /etc/os-release; uname -r; getenforce; cat /proc/cmdline
    lapis version; lapis doctor
    [ -d /var/lib/lapis/images ] || lapis init
    for _ in $(seq 60); do
      [ "$(lapis shell getprop sys.boot_completed 2>/dev/null)" = 1 ] && break; sleep 5
    done
    lapis status; lapis shell getprop sys.boot_completed; lapis app list | head' 2>&1 | tee "$WORK/smoke.log"
  ;;
*) echo "usage: $0 start|stop|ssh [cmd...]|deploy|setup|smoke|status" >&2; exit 2 ;;
esac
