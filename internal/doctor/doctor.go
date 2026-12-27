// Package doctor checks whether the host can run the container.
package doctor

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/igos-nusantara/lapis/internal/config"
	"github.com/igos-nusantara/lapis/internal/drivers"
	"github.com/igos-nusantara/lapis/internal/gpu"
	"github.com/igos-nusantara/lapis/internal/images"
	"github.com/igos-nusantara/lapis/internal/selinux"
	"github.com/igos-nusantara/lapis/internal/sysutil"
)

type level int

const (
	ok level = iota
	warn
	fail
)

func (l level) String() string {
	return [...]string{"  OK ", " WARN", " FAIL"}[l]
}

type check struct {
	name   string
	level  level
	detail string
	hint   string
}

// Run prints all checks and returns false when a required one fails.
func Run(w io.Writer) bool {
	var checks []check
	add := func(c check) { checks = append(checks, c) }

	// Kernel
	if okb, why := drivers.Available(); okb {
		add(check{name: "binder", detail: why})
	} else {
		hint := "enable CONFIG_ANDROID_BINDER_IPC=y and CONFIG_ANDROID_BINDERFS=y, or build the binder_linux DKMS module"
		if isSteamOS() {
			hint = "the SteamOS kernel ships without binder; build binder_linux for this kernel (see PLAN.md, SteamOS notes)"
		}
		add(check{name: "binder", level: fail, detail: why, hint: hint})
	}
	if sysutil.Exists("/dev/ashmem") {
		add(check{name: "ashmem", detail: "present"})
	} else {
		add(check{name: "ashmem", level: ok, detail: "absent, Android uses memfd (fine)"})
	}
	if sysutil.HasFilesystem("overlay") {
		add(check{name: "overlayfs", detail: "supported"})
	} else {
		add(check{name: "overlayfs", level: warn, detail: "not listed (module may load on demand)"})
	}
	if sysutil.Exists("/sys/fs/cgroup/cgroup.controllers") {
		add(check{name: "cgroup v2", detail: "unified hierarchy"})
	} else {
		add(check{name: "cgroup v2", level: warn, detail: "legacy/hybrid cgroups; freeze may not work"})
	}

	if c, show := selinuxCheck(); show {
		add(c)
	}

	// Userspace tools
	if v := systemdVersion(); v >= 250 {
		add(check{name: "systemd", detail: strconv.Itoa(v)})
	} else {
		add(check{name: "systemd", level: fail, detail: strconv.Itoa(v), hint: "systemd >= 250 is required"})
	}
	for _, tool := range []struct{ bin, pkg string }{
		{"systemd-nspawn", "systemd-container"},
		{"nsenter", "util-linux"},
		{"mount", "util-linux"},
	} {
		if p, err := exec.LookPath(tool.bin); err == nil {
			add(check{name: tool.bin, detail: p})
		} else {
			add(check{name: tool.bin, level: fail, detail: "missing", hint: "install the " + tool.pkg + " package"})
		}
	}

	// Graphics
	cfg, err := config.Load()
	if err != nil {
		add(check{name: "config", level: fail, detail: err.Error()})
		cfg = config.Default()
	}
	sel, err := gpu.Select(cfg.Container.DRMDevice)
	switch {
	case err != nil:
		add(check{name: "gpu", level: fail, detail: err.Error()})
	case sel.Node == "":
		add(gpuSoftware(sel.Skipped))
	case sel.Unverified != nil:
		dev := filepath.Base(sel.Node)
		add(check{name: "gpu", level: warn, detail: fmt.Sprintf("%s (%s), not verified: %v", sel.Node, gpu.KernelDriver(dev), sel.Unverified),
			hint: "run lapis doctor as root to check it; a virtio-gpu without 3D falls back to software rendering"})
	default:
		dev := filepath.Base(sel.Node)
		add(check{name: "gpu", detail: fmt.Sprintf("%s (%s, vulkan=%s)", sel.Node, gpu.KernelDriver(dev), gpu.VulkanDriver(dev))})
	}

	// Session
	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
		wl := filepath.Join(rt, envOr("WAYLAND_DISPLAY", "wayland-0"))
		if sysutil.Exists(wl) {
			add(check{name: "wayland", detail: wl})
		} else {
			add(check{name: "wayland", level: warn, detail: "no Wayland socket in this shell", hint: "run the session from a Wayland desktop"})
		}
		if sysutil.Exists(filepath.Join(rt, "pulse/native")) {
			add(check{name: "audio", detail: "PulseAudio/PipeWire socket found"})
		} else {
			add(check{name: "audio", level: warn, detail: "no pulse socket, Android will be silent"})
		}
	}

	// Images
	if images.Present(cfg.Images.Path) {
		add(check{name: "images", detail: cfg.Images.Path})
	} else {
		add(check{name: "images", level: warn, detail: "not downloaded", hint: "sudo lapis init"})
	}

	good := true
	for _, c := range checks {
		fmt.Fprintf(w, "[%s] %-15s %s\n", c.level, c.name, c.detail)
		if c.hint != "" {
			fmt.Fprintf(w, "        %-15s -> %s\n", "", c.hint)
		}
		if c.level == fail {
			good = false
		}
	}
	return good
}

// selinuxCheck reports whether the loaded policy lets the container domain
// use binder. Hosts without SELinux get no line.
func selinuxCheck() (check, bool) {
	if !selinux.Enabled() {
		return check{}, false
	}
	return selinuxResult(selinux.Enforcing(), selinux.BinderAllowed), true
}

func selinuxResult(enforcing bool, allowed func(string) ([]string, error)) check {
	c := check{name: "selinux"}
	mode := "permissive"
	if enforcing {
		mode = "enforcing"
	}
	missing, err := allowed(selinux.DefaultDomain)
	switch {
	case err != nil:
		c.level = warn
		c.detail = mode + ", cannot check binder policy: " + err.Error()
		c.hint = "run lapis doctor as root, or start the container once: it loads the policy module when needed"
	case len(missing) == 0:
		c.detail = mode + ", binder allowed for the container"
	case !enforcing:
		c.level = warn
		c.detail = mode + ", binder would be denied (" + strings.Join(missing, ",") + ")"
		c.hint = "sudo lapis install (or start the container) loads the " + selinux.ModuleName + " policy module"
	default:
		c.level = warn
		c.detail = mode + ", binder denied (" + strings.Join(missing, ",") + "); Android will not boot"
		c.hint = "sudo lapis install (or start the container) loads the " + selinux.ModuleName + " policy module"
	}
	return c
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func systemdVersion() int {
	out, err := sysutil.Output("systemctl", "--version")
	if err != nil {
		return 0
	}
	f := strings.Fields(out)
	if len(f) < 2 {
		return 0
	}
	v, _ := strconv.Atoi(f[1])
	return v
}

// gpuSoftware reports software rendering, naming the render nodes that were
// passed over so a 2D-only virtio-gpu does not look like a missing GPU.
func gpuSoftware(skipped []gpu.Skip) check {
	if len(skipped) == 0 {
		return check{name: "gpu", level: warn, detail: "no supported render node, software rendering (slow)"}
	}
	var why []string
	hint := ""
	for _, s := range skipped {
		why = append(why, fmt.Sprintf("%s: %s", s.Node, s.Reason))
		if s.Driver == "virtio_gpu" {
			hint = "in a VM, enable virgl (e.g. QEMU -device virtio-vga-gl -display gtk,gl=on) for GPU rendering"
		}
	}
	return check{name: "gpu", level: warn, detail: "software rendering (slow); skipped " + strings.Join(why, "; "), hint: hint}
}

func isSteamOS() bool {
	return sysutil.FileGet("/etc/os-release", "ID") == "steamos"
}
