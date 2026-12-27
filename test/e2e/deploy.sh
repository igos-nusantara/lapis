#!/bin/sh
# Builds lapis and installs it into the test VM.
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$HERE/../..
cd "$ROOT"
# A fresh Arch cloud image has none of the tools the phases use: headless sway
# and its helpers, python with dbus/gi (fake_notify.py), nft, adb, file, and a
# PulseAudio server (pipewire-pulse) whose socket lapis binds into Android.
# --needed makes this a no-op on an already provisioned disk.
"$HERE/vm.sh" ssh 'sudo pacman -Syu --needed --noconfirm sway grim wl-clipboard python python-dbus python-gobject nftables android-tools file pipewire pipewire-pulse wireplumber >/dev/null && systemctl --user start pipewire-pulse.socket'
# -Syu may replace the kernel; without its modules binder can't load, so boot it.
if ! "$HERE/vm.sh" ssh 'test -d /usr/lib/modules/$(uname -r)'; then
  "$HERE/vm.sh" ssh 'sudo systemctl reboot' || true
  sleep 10
  for _ in $(seq 60); do "$HERE/vm.sh" ssh true 2>/dev/null && break; sleep 5; done
fi
PATH=$HOME/.local/go/bin:$PATH CGO_ENABLED=0 go build -trimpath -o bin/lapis ./cmd/lapis
scp -q -i "$HERE/work/id_e2e" -P 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
  bin/lapis arch@127.0.0.1:/tmp/lapis
"$HERE/vm.sh" ssh 'sudo /tmp/lapis install >/dev/null && echo installed: $(command -v lapis); systemctl --user daemon-reload'
# The phases expect the GAPPS images (Play Store checks); download them once.
"$HERE/vm.sh" ssh '[ -e /var/lib/lapis/images/system.img ] && [ -e /var/lib/lapis/images/vendor.img ] || sudo lapis init -type GAPPS >/tmp/init.log 2>&1 || { tail -5 /tmp/init.log; exit 1; }'
