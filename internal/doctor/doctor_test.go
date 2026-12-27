package doctor

import (
	"errors"
	"strings"
	"testing"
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
