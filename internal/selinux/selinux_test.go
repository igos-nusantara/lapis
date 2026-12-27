package selinux

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeFS builds a selinuxfs with a binder class whose permissions are
// numbered 1..4 in Perms order.
func fakeFS(t *testing.T, enforce string) string {
	t.Helper()
	root := t.TempDir()
	write := func(p, v string) {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("enforce", enforce)
	write("class/binder/index", "93\n")
	for i, p := range Perms {
		write("class/binder/perms/"+p, string(rune('1'+i))+"\n")
	}
	old := fsRoot
	fsRoot = root
	t.Cleanup(func() { fsRoot = old })
	return root
}

func stubAV(t *testing.T, allowed uint64, got *[]string) {
	t.Helper()
	old := queryAV
	queryAV = func(scon, tcon string, class int, req uint64) (uint64, error) {
		if got != nil {
			*got = append(*got, scon, tcon)
		}
		if class != 93 || req != 0xf {
			t.Errorf("query class %d req %x, want 93 f", class, req)
		}
		return allowed & req, nil
	}
	t.Cleanup(func() { queryAV = old })
}

func stubRun(t *testing.T, out string, err error) *[][]string {
	t.Helper()
	var calls [][]string
	old := runCommand
	runCommand = func(name string, args ...string) ([]byte, error) {
		call := append([]string{name}, args...)
		if name == "semodule" && len(args) == 2 && args[0] == "-i" {
			b, rerr := os.ReadFile(args[1])
			if rerr != nil {
				t.Errorf("module file: %v", rerr)
			}
			call = append(call, string(b))
		}
		calls = append(calls, call)
		return []byte(out), err
	}
	t.Cleanup(func() { runCommand = old })
	return &calls
}

func TestDisabledHost(t *testing.T) {
	old := fsRoot
	fsRoot = filepath.Join(t.TempDir(), "missing")
	defer func() { fsRoot = old }()
	calls := stubRun(t, "", nil)
	if Enabled() || Enforcing() {
		t.Fatal("SELinux reported on a host without selinuxfs")
	}
	if m, err := BinderAllowed(DefaultDomain); err != nil || m != nil {
		t.Fatalf("BinderAllowed = %v, %v", m, err)
	}
	if done, err := Ensure(""); done || err != nil {
		t.Fatalf("Ensure = %v, %v", done, err)
	}
	if err := Remove(); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatalf("ran commands without SELinux: %v", *calls)
	}
}

func TestBinderAllowed(t *testing.T) {
	fakeFS(t, "1")
	if !Enforcing() {
		t.Fatal("not enforcing")
	}
	var ctxs []string
	stubAV(t, 0x2, &ctxs) // only "call"
	m, err := BinderAllowed("unconfined_service_t")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"set_context_mgr", "transfer", "impersonate"}; !reflect.DeepEqual(m, want) {
		t.Fatalf("missing = %v, want %v", m, want)
	}
	want := "system_u:system_r:unconfined_service_t:s0"
	if len(ctxs) != 2 || ctxs[0] != want || ctxs[1] != want {
		t.Fatalf("queried %v", ctxs)
	}
}

func TestNoBinderClass(t *testing.T) {
	root := fakeFS(t, "1")
	if err := os.RemoveAll(filepath.Join(root, "class")); err != nil {
		t.Fatal(err)
	}
	if m, err := BinderAllowed(DefaultDomain); err != nil || m != nil {
		t.Fatalf("BinderAllowed = %v, %v", m, err)
	}
}

func TestEnsureInstallsWhenDenied(t *testing.T) {
	root := fakeFS(t, "1")
	attr := filepath.Join(root, "attr")
	os.WriteFile(attr, []byte("system_u:system_r:container_lapis_t:s0\x00"), 0o644)
	old := selfAttr
	selfAttr = attr
	defer func() { selfAttr = old }()
	var ctxs []string
	stubAV(t, 0, &ctxs)
	calls := stubRun(t, "", nil)

	done, err := Ensure("")
	if err != nil || !done {
		t.Fatalf("Ensure = %v, %v", done, err)
	}
	if !strings.Contains(ctxs[0], ":container_lapis_t:") {
		t.Fatalf("checked %v, want the caller's domain", ctxs)
	}
	if len(*calls) != 1 || (*calls)[0][1] != "-i" || filepath.Base((*calls)[0][2]) != "lapis.cil" {
		t.Fatalf("calls = %v", *calls)
	}
	cil := (*calls)[0][3]
	for _, want := range []string{
		"(allow unconfined_service_t self (binder (set_context_mgr call transfer impersonate)))",
		"(allow container_lapis_t self (binder (set_context_mgr call transfer impersonate)))",
	} {
		if !strings.Contains(cil, want) {
			t.Errorf("module lacks %q:\n%s", want, cil)
		}
	}
}

func TestEnsureSkipsWhenAllowed(t *testing.T) {
	fakeFS(t, "1")
	stubAV(t, 0xf, nil)
	calls := stubRun(t, "", nil)
	if done, err := Ensure(DefaultDomain); done || err != nil {
		t.Fatalf("Ensure = %v, %v", done, err)
	}
	if len(*calls) != 0 {
		t.Fatalf("calls = %v", *calls)
	}
}

func TestEnsureReportsSemoduleFailure(t *testing.T) {
	fakeFS(t, "1")
	stubAV(t, 0, nil)
	stubRun(t, "libsemanage: error\nmore", os.ErrPermission)
	_, err := Ensure(DefaultDomain)
	if err == nil || !strings.Contains(err.Error(), "libsemanage: error") || strings.Contains(err.Error(), "more") {
		t.Fatalf("err = %v", err)
	}
}

func TestRemove(t *testing.T) {
	fakeFS(t, "0")
	calls := stubRun(t, "abrt\t100\nlapis\t400\tcil\n", nil)
	if err := Remove(); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || strings.Join((*calls)[1], " ") != "semodule -r lapis" {
		t.Fatalf("calls = %v", *calls)
	}

	calls = stubRun(t, "abrt\t100\nlapisx\n", nil)
	if err := Remove(); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatalf("removed a module that is not installed: %v", *calls)
	}
}

func TestModuleSkipsBadTypes(t *testing.T) {
	m := Module("a_t", "a_t", "", "b t)", "c_t")
	if strings.Count(m, "(allow a_t ") != 1 || strings.Contains(m, "b t") || !strings.Contains(m, "(allow c_t ") {
		t.Fatalf("module:\n%s", m)
	}
}

func TestParse(t *testing.T) {
	if v, err := parseAV("f 1f 0 ffffffff 3 0"); err != nil || v != 0xf {
		t.Fatalf("parseAV = %x, %v", v, err)
	}
	if _, err := parseAV("zz"); err == nil {
		t.Fatal("parsed garbage")
	}
	if got := contextType("system_u:system_r:unconfined_service_t:s0\x00"); got != "unconfined_service_t" {
		t.Fatalf("contextType = %q", got)
	}
}
