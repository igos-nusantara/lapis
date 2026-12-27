# lapis

**English** | [Bahasa Indonesia](README-ID.md)

Android with Google Play on any systemd-based Linux desktop. lapis boots a
LineageOS-based Android image inside a **systemd-nspawn** container on the host
kernel. The host side is a **single static Go binary** plus a few systemd units.

- Each Android app is its own Wayland window on your desktop.
- GPU acceleration through the host render node (Mesa); audio through PipeWire/PulseAudio.
- Google Play and Google services (GAPPS image), with optional ARM translation for ARM-only apps.
- App menu integration, desktop notifications, clipboard sync, adb, automatic freeze on suspend.

![Android desktop in one window](docs/screenshots/full-ui.png)

![Settings in the default tablet layout](docs/screenshots/tablet-settings.png)

![Two apps as their own, app-sized windows (phone mode)](docs/screenshots/app-windows.png)

## Inspiration

lapis is inspired by [Waydroid](https://waydro.id) and boots the same
LineageOS container images, but it is a separate implementation with **no LXC
and no Python**. Instead it works with:

- **systemd-nspawn** as the container runtime, managed by systemd units
  (socket-activated control service, `Type=notify` container unit, cgroup freezer,
  `DevicePolicy=closed`);
- a **pure-Go binder implementation** (no libgbinder) for the host services
  Android talks to: app list and launching, notifications, clipboard, power events;
- **built-in networking** in Go: nftables NAT over netlink, its own DHCP server and
  DNS forwarder (no dnsmasq, no iptables scripts), with Docker firewall integration;
- a **raw BPF seccomp filter** and a tiny PID-1 shim, both in the same binary;
- **one static binary** (`CGO_ENABLED=0`, amd64 and arm64), shipped as a tarball,
  `.deb`, `.rpm`, Arch package or systemd-sysext image.

## Requirements

- A kernel with binder (`CONFIG_ANDROID_BINDER_IPC` + `CONFIG_ANDROID_BINDERFS`,
  or the `binder_linux` module). Arch's stock and `-zen` kernels have it built in,
  Ubuntu ships it as a module; the SteamOS kernel does not.
- systemd ≥ 250 with `systemd-nspawn` (package `systemd-container` on Debian,
  Ubuntu and Fedora), util-linux.
- A Wayland session.

Run `lapis doctor` to check a host.

SELinux in enforcing mode (Fedora and other RHEL-style hosts) needs no manual
policy work. When the loaded policy denies binder to the container's domain
(`unconfined_service_t`), lapis loads a small policy module named `lapis` with
`semodule` during `lapis install` and on every container start;
`lapis uninstall` removes it. `lapis doctor` shows an `selinux` line: whether
binder is allowed or denied (in enforcing mode Android will not boot), with a
hint to run `sudo lapis install` or start the container. Run it as root:
otherwise it may only report that it cannot check the policy.

## Install

Pick one:

```sh
# Packages from a release (https://github.com/igos-nusantara/lapis/releases) or dist/
sudo apt install ./lapis_*_amd64.deb          # Debian/Ubuntu (pulls systemd-container)
sudo dnf install ./lapis-*.x86_64.rpm         # Fedora
sudo pacman -U lapis-*-x86_64.pkg.tar.zst     # Arch

# Image-based systems (SteamOS, Fedora Atomic): systemd-sysext
sudo mkdir -p /var/lib/extensions
sudo tar -C /var/lib/extensions -xzf lapis-sysext-*-amd64.tar.gz
sudo systemd-sysext refresh && sudo systemctl daemon-reload
sudo systemctl enable --now lapis-control.socket

# Or straight from the binary
sudo ./lapis install
```

## Use

```sh
sudo lapis init -type GAPPS            # download Android (~1.3 GB)
systemctl --user start lapis-session   # or: lapis session start
lapis app list
lapis app launch com.android.vending
lapis show-full-ui                     # whole Android desktop in one window
```

Apps also appear in the desktop's app menu (`lapis.<package>.desktop`).

### Installing apps

App stores (such as an F-Droid client on the desktop) and scripts install
APK files through the control service, without adb:

```sh
lapis app install ~/Downloads/app.apk   # install, or update to a newer version
lapis app packages                      # installed apps and their version codes
lapis app uninstall org.example.app
```

The APK must be a regular file the caller owns, outside `/tmp` (the control
service has a private `/tmp`). Split APKs are not supported this way.

### Tablet or phone layout

Android picks its layout from the screen's smallest width. lapis defaults
to **tablet**: density 160 and every app opened maximized to the display, so
apps use their tablet layouts (two-pane settings, wide lists).

```sh
lapis display                  # show the current mode
sudo lapis display phone       # phone layout, phone-sized app windows
sudo lapis display tablet      # back to the default
sudo lapis display 200         # custom density
sudo lapis display freeform    # keep the mode, but don't maximize apps
```

Or in `/var/lib/lapis/lapis.toml`:

```toml
[display]
mode = "tablet"        # "tablet" or "phone"
# density = 200        # dpi, overrides mode
# windows = "maximized" # or "freeform"
```

Restart the session to apply.

### Window size

Each app's host window is as large as the app, and the app follows its
window: resize it, maximize it or let a tiling window manager place it, and
the Android app relays out to that size. In tablet mode apps open maximized,
in phone mode at their phone size. lapis does this with a small Wayland
proxy between Android and your compositor, which also keeps the compositor
from resizing the whole Android display. To get the images' original
behavior (every window as large as the display, fixed):

```sh
sudo lapis display full    # or: fit (default)
```

![A floating window resized to 700x500: Settings relays out to it](docs/screenshots/window-resized.png)

![Two apps tiled side by side, each laid out for its tile](docs/screenshots/tiled-apps.png)

### On-screen keyboard

Android sees the desktop's keyboard as a hardware keyboard, so lapis hides
Android's on-screen keyboard and you type with the host keyboard. To show
it anyway, set this in `/var/lib/lapis/lapis.toml` and run `lapis restart`:

```toml
[input]
soft_keyboard = true
```

### GPU and games

lapis hands the host's render node to Android, which renders with Mesa
(AMD, Intel and other Mesa drivers; NVIDIA's proprietary driver falls back to
software rendering). Games run in their own windows, including those that
draw into a separate surface (SDL and similar engines): lapis preloads a small
library into Android's display service that ties such surfaces to their app's
window. SuperTuxKart in 3D at 60 fps:

![SuperTuxKart racing in its own window on the GPU](docs/screenshots/gpu-supertuxkart.png)

![Mindustry in its own window](docs/screenshots/gpu-mindustry.png)

Game controllers (USB or Bluetooth) that the host sees as joysticks are
passed to Android as they are plugged in or paired, so games and emulators
find them like on a phone. Other Bluetooth devices need nothing from lapis:
headsets play Android's sound through the host's audio, and mice and
keyboards reach Android through the desktop.

### Everyday apps

Shopping and other ARM-only apps run with ARM translation (below). Shopee
(portrait, in a phone-sized window) and Tokopedia (tablet layout) side by side:

![Shopee and Tokopedia as their own windows](docs/screenshots/apps-shopee-tokopedia.png)

### Google Play certification

```sh
sudo lapis gapps-id
```

Register the printed id at <https://www.google.com/android/uncertified>,
then clear the Play Store's data or restart the session.

### ARM-only apps

```sh
sudo lapis extras install libhoudini   # runs the most apps, on Intel and AMD
systemctl --user restart lapis-session
```

`libndk` is the alternative (faster on AMD), but some apps abort under it;
Tokopedia, for example, only starts with `libhoudini`. Install one of the two.
(`lapis restart` restarts the session too.)

An app store setting such as "show ARM-only apps" is not enough on its own:
without a translation layer Android cannot run the app's ARM code. When
`lapis app install` gets Android's `INSTALL_FAILED_NO_MATCHING_ABIS` and no
translation layer is installed, it says so and prints the commands above. If
one is installed, it asks you to restart Android (`lapis restart`) and check
that `sudo lapis shell getprop ro.product.cpu.abilist` lists `arm64-v8a`.
Installs from inside Android (Play Store, F-Droid) still show Android's own
error.

### Other commands

| Command | Purpose |
|---|---|
| `lapis status` | container state |
| `lapis freeze` / `unfreeze` | pause Android (done automatically when the host sleeps) |
| `lapis adb connect` | authorize your adb key and connect |
| `sudo lapis shell`, `sudo lapis logcat` | debugging |
| `sudo lapis upgrade` | update the Android images |

## Development

```sh
go test ./...
scripts/release.sh                      # dist/: tarballs, deb, rpm, Arch, sysext
git tag v0.6.0 && git push origin v0.6.0  # CI builds and publishes every package
test/e2e/vm.sh start                    # Arch VM (KVM, in podman) for end-to-end tests
test/e2e/all.sh                         # every phase, end to end
```

See [PLAN.md](PLAN.md) for the design and the test results, and
[AGENTS.md](AGENTS.md) for contributor and agent guidance.

## License

MIT, see [LICENSE](LICENSE).
