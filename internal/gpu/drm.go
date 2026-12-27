package gpu

import (
	"bytes"
	"fmt"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A virtio-gpu render node exists whether or not the host side offers 3D
// (QEMU -vga virtio without virgl), and minigbm inside Android cannot
// allocate GPU-writeable buffers on a 2D-only one: SurfaceFlinger then
// crash-loops. Nothing in sysfs tells the two apart, so ask the driver:
// DRM_IOCTL_VERSION (a core ioctl every DRM driver answers) names the
// driver, and only for virtio_gpu do we send its private
// DRM_IOCTL_VIRTGPU_GETPARAM(VIRTGPU_PARAM_3D_FEATURES), which reports
// whether virgl is enabled. Driver-private ioctl numbers overlap between
// drivers, hence the name check first.

// drmVersion mirrors struct drm_version (uapi/drm/drm.h); uintptr matches
// size_t and pointers, so the layout is right on 32- and 64-bit.
type drmVersion struct {
	major, minor, patch int32
	nameLen             uintptr
	name                uintptr
	dateLen             uintptr
	date                uintptr
	descLen             uintptr
	desc                uintptr
}

// drmVirtgpuGetparam mirrors struct drm_virtgpu_getparam (uapi/drm/virtgpu_drm.h):
// value holds a user pointer the kernel writes an int to.
type drmVirtgpuGetparam struct {
	param uint64
	value uint64
}

const (
	drmCommandBase         = 0x40
	drmVirtgpuGetparamNr   = 0x03
	virtgpuParam3DFeatures = 1
)

// iowr is the generic Linux _IOWR encoding (amd64, arm64 and most others).
func iowr(typ, nr, size uintptr) uintptr {
	return 3<<30 | size<<16 | typ<<8 | nr
}

var (
	ioctlDRMVersion      = iowr('d', 0x00, unsafe.Sizeof(drmVersion{}))
	ioctlVirtgpuGetparam = iowr('d', drmCommandBase+drmVirtgpuGetparamNr, unsafe.Sizeof(drmVirtgpuGetparam{}))
)

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// drmDriverName returns the DRM driver name of an open DRM node.
func drmDriverName(fd int) (string, error) {
	name := make([]byte, 64)
	v := drmVersion{nameLen: uintptr(len(name)), name: uintptr(unsafe.Pointer(&name[0]))}
	err := ioctl(fd, ioctlDRMVersion, unsafe.Pointer(&v))
	runtime.KeepAlive(name)
	if err != nil {
		return "", fmt.Errorf("DRM_IOCTL_VERSION: %w", err)
	}
	n := min(int(v.nameLen), len(name))
	return string(bytes.TrimRight(name[:n], "\x00")), nil
}

// virtgpu3D reports whether an open virtio_gpu node has 3D (virgl) support.
func virtgpu3D(fd int) (bool, error) {
	val := new(int32)
	p := drmVirtgpuGetparam{param: virtgpuParam3DFeatures, value: uint64(uintptr(unsafe.Pointer(val)))}
	err := ioctl(fd, ioctlVirtgpuGetparam, unsafe.Pointer(&p))
	runtime.KeepAlive(val)
	if err != nil {
		return false, fmt.Errorf("VIRTGPU_GETPARAM 3D_FEATURES: %w", err)
	}
	return *val != 0, nil
}

// probeNode inspects one render node.
func probeNode(path string) nodeInfo {
	info := nodeInfo{driver: KernelDriver(filepath.Base(path))}
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		info.err = fmt.Errorf("open %s: %w", path, err)
		return info
	}
	defer unix.Close(fd)
	name, err := drmDriverName(fd)
	if err != nil {
		info.err = err
		return info
	}
	if info.driver == "" {
		info.driver = name
	}
	if name != "virtio_gpu" {
		return info
	}
	// sysfs names the virtio transport (virtio-pci); the DRM name is clearer.
	info.driver = name
	has3D, err := virtgpu3D(fd)
	if err != nil {
		// A virtio_gpu that cannot even answer this is no safer bet than
		// software rendering, which always works.
		info.err = err
		info.no3D = true
		return info
	}
	info.no3D = !has3D
	return info
}
