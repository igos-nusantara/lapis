package control

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/igos-nusantara/lapis/internal/container"
	"github.com/igos-nusantara/lapis/internal/paths"
	"github.com/igos-nusantara/lapis/internal/sysutil"
)

// Wayland has no protocol for game controllers, so Android gets the host's
// evdev nodes for them. The container may read and write those nodes but not
// create any (no "m" in DeviceAllow), and every input node in it that is not
// a current controller is removed, so a minor number reused by a keyboard
// never reaches Android.

const (
	inputMajor = 13
	aidInput   = 1004 // Android's input group, which InputFlinger reads with
)

// syncGamepads makes the container's /dev/input hold exactly the host's
// game controllers.
func syncGamepads() error {
	pid, err := container.LeaderPID()
	if err != nil {
		return err
	}
	root, err := os.Open(fmt.Sprintf("/proc/%d/root", pid))
	if err != nil {
		return err
	}
	defer root.Close()
	return syncInputDir(root, hostGamepads(), func(name string) error {
		return sysutil.Run("systemctl", "set-property", "--runtime", paths.ContainerUnit,
			"DeviceAllow=/dev/input/"+name+" rw")
	})
}

// syncInputDir makes root's dev/input hold the input nodes in want (name to
// minor), calling allow before creating each.
func syncInputDir(root *os.File, want map[string]uint32, allow func(name string) error) error {
	fd, err := openDirNoFollow(int(root.Fd()), "dev", "input")
	if errors.Is(err, unix.ENOENT) {
		return nil // Android's hwcomposer creates it once the display is up
	}
	if err != nil {
		return fmt.Errorf("open container /dev/input: %w", err)
	}
	dir := os.NewFile(uintptr(fd), "/dev/input")
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}

	want = maps.Clone(want)
	for _, name := range names {
		var st unix.Stat_t
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil ||
			st.Mode&unix.S_IFMT != unix.S_IFCHR || unix.Major(st.Rdev) != inputMajor {
			continue // the hwcomposer's input FIFOs
		}
		if minor, ok := want[name]; ok && unix.Minor(st.Rdev) == minor {
			delete(want, name)
			continue
		}
		if err := unix.Unlinkat(fd, name, 0); err != nil {
			return err
		}
	}

	old := unix.Umask(0)
	defer unix.Umask(old)
	for name, minor := range want {
		if err := allow(name); err != nil {
			return err
		}
		if err := unix.Mknodat(fd, name, unix.S_IFCHR|0o660, int(unix.Mkdev(inputMajor, minor))); err != nil {
			return err
		}
		if err := unix.Fchownat(fd, name, 0, aidInput, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
	}
	return nil
}

// openDirNoFollow opens the directory dirfd/names[0]/names[1]/... one
// component at a time, refusing symlinks: the container's root owns this
// tree, so nothing may lead out of it. openat2's RESOLVE_NO_SYMLINKS would do
// the same in one call, but systemd's RestrictSUIDSGID= (set on the control
// service) makes openat2 fail with ENOSYS, as its seccomp filter cannot read
// the mode inside struct open_how.
func openDirNoFollow(dirfd int, names ...string) (int, error) {
	fd := dirfd
	for _, name := range names {
		next, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if fd != dirfd {
			unix.Close(fd)
		}
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

// hostGamepads returns the host's game controllers: event node name to
// minor number, as udev classified them.
func hostGamepads() map[string]uint32 {
	found := map[string]uint32{}
	nodes, _ := filepath.Glob("/sys/class/input/event*")
	for _, n := range nodes {
		dev, err := os.ReadFile(filepath.Join(n, "dev"))
		if err != nil {
			continue
		}
		major, minor, _ := strings.Cut(strings.TrimSpace(string(dev)), ":")
		m, err := strconv.ParseUint(minor, 10, 32)
		if major != strconv.Itoa(inputMajor) || err != nil {
			continue
		}
		db, err := os.ReadFile("/run/udev/data/c" + major + ":" + minor)
		if err == nil && isJoystick(string(db)) {
			found[filepath.Base(n)] = uint32(m)
		}
	}
	return found
}

// isJoystick reads a udev database entry.
func isJoystick(db string) bool {
	for _, line := range strings.Split(db, "\n") {
		if line == "E:ID_INPUT_JOYSTICK=1" {
			return true
		}
	}
	return false
}
