package extras

import (
	"slices"
	"strings"
	"testing"
)

func TestTranslationIn(t *testing.T) {
	for _, c := range []struct {
		installed []string
		want      string
	}{
		{nil, ""},
		{[]string{"something-else"}, ""},
		{[]string{"libndk"}, "libndk"},
		{[]string{"other", "libhoudini"}, "libhoudini"},
	} {
		if got := translationIn(c.installed); got != c.want {
			t.Errorf("translationIn(%q) = %q, want %q", c.installed, got, c.want)
		}
	}
	if _, err := Find(DefaultTranslation); err != nil {
		t.Errorf("DefaultTranslation %q is not in the catalog: %v", DefaultTranslation, err)
	}
}

// The ABI props must advertise ARM ABIs, or PackageManager still rejects
// ARM-only APKs with INSTALL_FAILED_NO_MATCHING_ABIS after install.
func TestTranslationProps(t *testing.T) {
	for _, e := range Catalog {
		if e.props["ro.dalvik.vm.native.bridge"] == "" {
			t.Errorf("%s: no native bridge library", e.ID)
		}
		for _, k := range []string{"ro.product.cpu.abilist", "ro.product.cpu.abilist64"} {
			if v := e.props[k]; v == "" || !contains(v, "arm64-v8a") {
				t.Errorf("%s: %s = %q, want arm64-v8a listed", e.ID, k, v)
			}
		}
		if v := e.props["ro.product.cpu.abilist32"]; !contains(v, "armeabi-v7a") {
			t.Errorf("%s: ro.product.cpu.abilist32 = %q, want armeabi-v7a listed", e.ID, v)
		}
	}
}

func contains(list, abi string) bool {
	return slices.Contains(strings.Split(list, ","), abi)
}
