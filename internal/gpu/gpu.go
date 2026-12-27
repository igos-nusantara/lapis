// Package gpu picks the DRM render node handed to the container and maps
// it to the Android graphics HAL names.
package gpu

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/igos-nusantara/lapis/internal/sysutil"
)

// Drivers whose userspace Mesa inside Android cannot drive.
var unsupported = map[string]bool{"nvidia": true}

func KernelDriver(renderDev string) string {
	return sysutil.FileGet(fmt.Sprintf("/sys/class/drm/%s/device/uevent", renderDev), "DRIVER")
}

// Skip is a render node that was found but is not handed to Android.
type Skip struct {
	Node   string
	Driver string
	Reason string
}

// Selection is the outcome of picking a render node.
type Selection struct {
	Node    string // "" means software rendering
	Skipped []Skip
	// Unverified is set when Node could not be opened to check it (e.g.
	// doctor run by a user outside the render group); it is picked anyway,
	// as the root-run container start re-checks it.
	Unverified error
}

// nodeInfo is what probing one render node found.
type nodeInfo struct {
	driver string // DRM driver name, or the sysfs driver when the node could not be opened
	no3D   bool   // a virtio_gpu without 3D (virgl): minigbm cannot allocate on it
	err    error  // the node could not be opened or queried
}

// Seams for tests.
var (
	probe     = probeNode
	listNodes = func() []string {
		nodes, _ := filepath.Glob("/dev/dri/renderD*")
		return nodes
	}
)

// RenderNode returns the render node to use, or "" for software rendering.
func RenderNode(override string) (string, error) {
	s, err := Select(override)
	return s.Node, err
}

// Select picks the render node like RenderNode and also says which nodes it
// passed over and why.
func Select(override string) (Selection, error) {
	var s Selection
	nodes := []string{override}
	if override != "" {
		if !sysutil.Exists(override) {
			return s, fmt.Errorf("configured drm_device %s does not exist", override)
		}
	} else {
		nodes = listNodes()
		sort.Strings(nodes)
	}
	for _, n := range nodes {
		info := probe(n)
		switch {
		case unsupported[info.driver]:
			s.Skipped = append(s.Skipped, Skip{n, info.driver, "Mesa in Android cannot drive " + info.driver})
		case info.no3D:
			s.Skipped = append(s.Skipped, Skip{n, info.driver, "virtio-gpu without 3D (virgl) acceleration"})
		default:
			s.Node, s.Unverified = n, info.err
			return s, nil
		}
	}
	return s, nil
}

// VulkanDriver maps the kernel driver to the ro.hardware.vulkan value.
func VulkanDriver(renderDev string) string {
	mapping := map[string]string{
		"i915":     "intel",
		"xe":       "intel",
		"amdgpu":   "radeon",
		"panfrost": "panfrost",
		"msm":      "freedreno",
		"msm_dpu":  "freedreno",
		"vc4":      "broadcom",
		"nouveau":  "nouveau",
	}
	drv := KernelDriver(renderDev)
	if drv == "i915" && intelGen(renderDev) > 0 && intelGen(renderDev) < 9 {
		return "intel_hasvk"
	}
	return mapping[drv]
}

// intelGen reads the GPU generation from debugfs; 0 when unknown.
func intelGen(renderDev string) int {
	minor := sysutil.FileGet(fmt.Sprintf("/sys/class/drm/%s/uevent", renderDev), "MINOR")
	data, err := os.ReadFile(fmt.Sprintf("/sys/kernel/debug/dri/%s/i915_capabilities", minor))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "graphics version:") || strings.HasPrefix(line, "gen:") {
			f := strings.Fields(line)
			n, _ := strconv.Atoi(f[len(f)-1])
			return n
		}
	}
	return 0
}
