#!/bin/sh
# Starts the Arch Linux test VM inside the lapis-vmhost container.
# Usage: test/e2e/vm.sh start|stop|ssh [cmd...]|status
# E2E_GPU=virgl gives the guest a virtio-gpu backed by the host's render
# node (E2E_RENDER_NODE, default /dev/dri/renderD128).
# E2E_ENGINE picks the container engine: podman if installed, else docker.
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
WORK=$HERE/work
NAME=lapis-e2e-vm
IMAGE=localhost/lapis-vmhost # podman's name for a local build; valid on docker too
ARCH_IMG=https://geo.mirror.pkgbuild.com/images/latest/Arch-Linux-x86_64-cloudimg.qcow2
if [ -z "${E2E_ENGINE:-}" ]; then
  if command -v podman >/dev/null 2>&1; then E2E_ENGINE=podman; else E2E_ENGINE=docker; fi
fi
ENGINE=$E2E_ENGINE
# Rootless podman maps container root to the caller. Docker runs it as real
# root, which would leave root-owned files in $WORK, so run as the caller
# there and add the groups that own the devices QEMU opens.
RUN_USER=
if [ "$ENGINE" = docker ]; then
  RUN_USER="--user $(id -u):$(id -g) --group-add $(stat -c %g /dev/kvm)"
fi
SSH="ssh -q -i $WORK/id_e2e -p 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 arch@127.0.0.1"

seed() {
  mkdir -p "$WORK/seed"
  cat > "$WORK/seed/meta-data" <<META
instance-id: lapis-e2e
local-hostname: lapis-e2e
META
  cat > "$WORK/seed/user-data" <<USER
#cloud-config
users:
  - name: arch
    sudo: ALL=(ALL) NOPASSWD:ALL
    shell: /bin/bash
    ssh_authorized_keys:
      - $(cat "$WORK/id_e2e.pub")
USER
}

case "${1:-}" in
start)
  mkdir -p "$WORK"
  # First run: the VM host image, an SSH key and the Arch cloud image.
  $ENGINE image inspect "$IMAGE" >/dev/null 2>&1 ||
    $ENGINE build -t "$IMAGE" - < "$HERE/Containerfile" # no context: work/ holds disk images
  [ -f "$WORK/id_e2e" ] || ssh-keygen -q -t ed25519 -N '' -C lapis-e2e -f "$WORK/id_e2e"
  [ -f "$WORK/arch.qcow2" ] || {
    curl -fL -o "$WORK/arch.qcow2.part" "$ARCH_IMG"
    mv "$WORK/arch.qcow2.part" "$WORK/arch.qcow2"
  }
  [ -f "$WORK/disk.qcow2" ] || {
    cp "$WORK/arch.qcow2" "$WORK/disk.qcow2"
    $ENGINE run --rm $RUN_USER -v "$WORK:/work:z" "$IMAGE" qemu-img resize /work/disk.qcow2 30G
  }
  seed
  $ENGINE rm -f "$NAME" >/dev/null 2>&1 || true
  gpu_dev= display="-display none"
  if [ "${E2E_GPU:-}" = virgl ]; then
    node=${E2E_RENDER_NODE:-/dev/dri/renderD128}
    gpu_dev="--device $node"
    [ "$ENGINE" = docker ] && gpu_dev="$gpu_dev --group-add $(stat -c %g "$node")"
    display="-device virtio-gpu-gl-pci -display egl-headless,rendernode=$node"
  fi
  $ENGINE run -d --name "$NAME" $RUN_USER --device /dev/kvm $gpu_dev -e DISPLAY_ARGS="$display" -p 127.0.0.1:2222:2222 \
    -v "$WORK:/work:z" "$IMAGE" sh -c '
      mkisofs -quiet -o /work/seed.iso -V cidata -J -r /work/seed &&
      exec qemu-system-x86_64 -enable-kvm -cpu host -machine q35 -smp 4 -m 6G \
        -drive file=/work/disk.qcow2,if=virtio,discard=unmap \
        -drive file=/work/seed.iso,if=virtio,format=raw,readonly=on \
        -nic user,model=virtio-net-pci,hostfwd=tcp::2222-:22 \
        $DISPLAY_ARGS -serial file:/work/serial.log -monitor none'
  ;;
stop)
  # Clean shutdown, so the guest flushes its disk before QEMU exits.
  $SSH 'sudo systemctl poweroff' >/dev/null 2>&1 || true
  for _ in $(seq 60); do [ -z "$($ENGINE ps -q -f name=$NAME)" ] && break; sleep 1; done
  $ENGINE rm -f "$NAME" >/dev/null 2>&1 || true ;;
status) $ENGINE ps --filter name="$NAME" ;;
ssh) shift; exec $SSH "$@" ;;
*) echo "usage: $0 start|stop|ssh|status" >&2; exit 2 ;;
esac
