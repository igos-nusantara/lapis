package gpu

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func fake(t *testing.T, nodes []string, infos map[string]nodeInfo) {
	t.Helper()
	oldProbe, oldList := probe, listNodes
	t.Cleanup(func() { probe, listNodes = oldProbe, oldList })
	listNodes = func() []string { return nodes }
	probe = func(n string) nodeInfo {
		info, ok := infos[n]
		if !ok {
			t.Fatalf("unexpected probe of %s", n)
		}
		return info
	}
}

func TestSelect(t *testing.T) {
	errPerm := errors.New("open: permission denied")
	cases := []struct {
		name     string
		nodes    []string
		infos    map[string]nodeInfo
		want     string
		skipped  int
		unverify bool
	}{
		{"none", nil, nil, "", 0, false},
		{"amdgpu", []string{"/dev/dri/renderD128"},
			map[string]nodeInfo{"/dev/dri/renderD128": {driver: "amdgpu"}}, "/dev/dri/renderD128", 0, false},
		{"virtio with virgl", []string{"/dev/dri/renderD128"},
			map[string]nodeInfo{"/dev/dri/renderD128": {driver: "virtio_gpu"}}, "/dev/dri/renderD128", 0, false},
		{"virtio without 3D", []string{"/dev/dri/renderD128"},
			map[string]nodeInfo{"/dev/dri/renderD128": {driver: "virtio_gpu", no3D: true}}, "", 1, false},
		{"nvidia then i915, sorted", []string{"/dev/dri/renderD129", "/dev/dri/renderD128"},
			map[string]nodeInfo{
				"/dev/dri/renderD128": {driver: "nvidia"},
				"/dev/dri/renderD129": {driver: "i915"},
			}, "/dev/dri/renderD129", 1, false},
		{"virtio 2D then amdgpu", []string{"/dev/dri/renderD128", "/dev/dri/renderD129"},
			map[string]nodeInfo{
				"/dev/dri/renderD128": {driver: "virtio_gpu", no3D: true},
				"/dev/dri/renderD129": {driver: "amdgpu"},
			}, "/dev/dri/renderD129", 1, false},
		{"unopenable is kept", []string{"/dev/dri/renderD128"},
			map[string]nodeInfo{"/dev/dri/renderD128": {driver: "i915", err: errPerm}}, "/dev/dri/renderD128", 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake(t, c.nodes, c.infos)
			s, err := Select("")
			if err != nil {
				t.Fatal(err)
			}
			if s.Node != c.want || len(s.Skipped) != c.skipped || (s.Unverified != nil) != c.unverify {
				t.Errorf("got %+v, want node %q, %d skipped, unverified %v", s, c.want, c.skipped, c.unverify)
			}
			if n, _ := RenderNode(""); n != c.want {
				t.Errorf("RenderNode = %q, want %q", n, c.want)
			}
		})
	}
}

func TestSelectOverride(t *testing.T) {
	dev := filepath.Join(t.TempDir(), "renderD200")
	if err := os.WriteFile(dev, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fake(t, nil, map[string]nodeInfo{dev: {driver: "virtio_gpu", no3D: true}})
	s, err := Select(dev)
	if err != nil || s.Node != "" || len(s.Skipped) != 1 || s.Skipped[0].Node != dev {
		t.Errorf("override virtio 2D: %+v, %v", s, err)
	}
	fake(t, nil, map[string]nodeInfo{dev: {driver: "amdgpu"}})
	if s, err := Select(dev); err != nil || s.Node != dev {
		t.Errorf("override amdgpu: %+v, %v", s, err)
	}
	if _, err := Select(dev + "-missing"); err == nil {
		t.Error("missing override: no error")
	}
}

func TestIoctlNumbers(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("values below are for 64-bit")
	}
	// From <drm/drm.h> and <drm/virtgpu_drm.h> on x86_64/aarch64.
	if ioctlDRMVersion != 0xc0406400 {
		t.Errorf("DRM_IOCTL_VERSION = %#x", ioctlDRMVersion)
	}
	if ioctlVirtgpuGetparam != 0xc0106443 {
		t.Errorf("DRM_IOCTL_VIRTGPU_GETPARAM = %#x", ioctlVirtgpuGetparam)
	}
}

// TestProbeHost probes the real render nodes; it only checks nothing breaks.
func TestProbeHost(t *testing.T) {
	nodes, _ := filepath.Glob("/dev/dri/renderD*")
	for _, n := range nodes {
		info := probeNode(n)
		t.Logf("%s: driver=%s no3D=%v err=%v", n, info.driver, info.no3D, info.err)
	}
}
