package doctor

import (
	"errors"
	"strings"
	"testing"

	"github.com/igos-nusantara/lapis/internal/gpu"
)

func TestSELinuxResult(t *testing.T) {
	for _, tc := range []struct {
		name      string
		enforcing bool
		missing   []string
		err       error
		level     level
		detail    string
	}{
		{"allowed", true, nil, nil, ok, "enforcing, binder allowed"},
		{"denied", true, []string{"set_context_mgr"}, nil, warn, "binder denied (set_context_mgr)"},
		{"permissive", false, []string{"call"}, nil, warn, "permissive, binder would be denied"},
		{"unknown", true, nil, errors.New("permission denied"), warn, "cannot check"},
	} {
		c := selinuxResult(tc.enforcing, func(d string) ([]string, error) {
			if d != "unconfined_service_t" {
				t.Errorf("%s: checked domain %q", tc.name, d)
			}
			return tc.missing, tc.err
		})
		if c.level != tc.level || !strings.Contains(c.detail, tc.detail) {
			t.Errorf("%s: got [%s] %s", tc.name, c.level, c.detail)
		}
		if c.level != ok && c.hint == "" {
			t.Errorf("%s: warning without hint", tc.name)
		}
	}
}

func TestGPUSoftware(t *testing.T) {
	c := gpuSoftware([]gpu.Skip{{Node: "/dev/dri/renderD128", Driver: "virtio_gpu", Reason: "virtio-gpu without 3D (virgl) acceleration"}})
	if c.level != warn || !strings.Contains(c.detail, "software rendering") || !strings.Contains(c.detail, "renderD128") || c.hint == "" {
		t.Errorf("virtio 2D: %+v", c)
	}
	if c := gpuSoftware(nil); c.level != warn || c.hint != "" {
		t.Errorf("no node: %+v", c)
	}
}
