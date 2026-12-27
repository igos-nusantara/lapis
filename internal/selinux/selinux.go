// Package selinux lets the container use binder on SELinux-enforcing hosts.
//
// The container unit runs in the domain systemd gives a service started
// from a bin_t executable (unconfined_service_t on Fedora). Fedora's policy
// does not grant that domain the binder class, so servicemanager dies on
// set_context_mgr. lapis ships a tiny CIL module that grants it, loaded with
// semodule only when the loaded policy actually denies binder.
package selinux

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// ModuleName is the name the policy module is installed under.
const ModuleName = "lapis"

// DefaultDomain is the domain the container runs in on Fedora/RHEL-style
// targeted policies.
const DefaultDomain = "unconfined_service_t"

// Perms are the binder permissions Android's service managers and apps need.
var Perms = []string{"set_context_mgr", "call", "transfer", "impersonate"}

// Overridable in tests.
var (
	fsRoot     = "/sys/fs/selinux"
	selfAttr   = "/proc/self/attr/current"
	runCommand = func(name string, args ...string) ([]byte, error) {
		return exec.Command(name, args...).CombinedOutput()
	}
	queryAV = computeAV
)

// Enabled reports whether SELinux is active on the host.
func Enabled() bool {
	_, err := os.Stat(filepath.Join(fsRoot, "enforce"))
	return err == nil
}

// Enforcing reports whether SELinux is enabled and enforcing.
func Enforcing() bool {
	b, err := os.ReadFile(filepath.Join(fsRoot, "enforce"))
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// CurrentDomain returns the type of the calling process, e.g.
// unconfined_service_t when called from the container unit.
func CurrentDomain() (string, error) {
	b, err := os.ReadFile(selfAttr)
	if err != nil {
		return "", fmt.Errorf("read SELinux context: %w", err)
	}
	t := contextType(string(b))
	if t == "" {
		return "", fmt.Errorf("unexpected SELinux context %q", strings.TrimRight(string(b), "\x00\n"))
	}
	return t, nil
}

// contextType returns the type field of user:role:type[:level].
func contextType(ctx string) string {
	f := strings.Split(strings.TrimRight(ctx, "\x00\n"), ":")
	if len(f) < 3 {
		return ""
	}
	return f[2]
}

// context builds a process context for domain, with s0 as level: binder
// checks in targeted policy depend on the type only.
func context(domain string) string {
	return "system_u:system_r:" + domain + ":s0"
}

// BinderAllowed asks the loaded policy whether domain may use every binder
// permission lapis needs on itself. It returns the missing permissions.
// Hosts without SELinux, or whose policy has no binder class, allow all.
func BinderAllowed(domain string) (missing []string, err error) {
	if !Enabled() {
		return nil, nil
	}
	classDir := filepath.Join(fsRoot, "class", "binder")
	idx, err := readInt(filepath.Join(classDir, "index"))
	if errors.Is(err, os.ErrNotExist) {
		// Unknown classes are allowed or denied by handle_unknown; without
		// the class the kernel does not check binder at all here.
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("binder class: %w", err)
	}
	var want uint64
	bits := map[string]uint64{}
	for _, p := range Perms {
		n, err := readInt(filepath.Join(classDir, "perms", p))
		if err != nil {
			// A policy that does not know the permission cannot deny it.
			continue
		}
		bits[p] = 1 << (n - 1)
		want |= bits[p]
	}
	ctx := context(domain)
	allowed, err := queryAV(ctx, ctx, int(idx), want)
	if err != nil {
		return nil, err
	}
	for _, p := range Perms {
		if b, ok := bits[p]; ok && allowed&b == 0 {
			missing = append(missing, p)
		}
	}
	return missing, nil
}

// computeAV is security_compute_av through selinuxfs: write the query to
// the access file and read the decision back from the same descriptor.
func computeAV(scon, tcon string, class int, req uint64) (uint64, error) {
	f, err := os.OpenFile(filepath.Join(fsRoot, "access"), os.O_RDWR, 0)
	if err != nil {
		return 0, fmt.Errorf("query SELinux policy: %w", err)
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "%s %s %d %x", scon, tcon, class, req); err != nil {
		return 0, fmt.Errorf("query SELinux policy for %s: %w", scon, err)
	}
	buf := make([]byte, 256)
	n, err := f.Read(buf)
	if err != nil {
		return 0, fmt.Errorf("read SELinux decision: %w", err)
	}
	return parseAV(string(buf[:n]))
}

// parseAV takes the allowed vector from "allowed decided auditallow ...".
func parseAV(s string) (uint64, error) {
	f := strings.Fields(s)
	if len(f) < 2 {
		return 0, fmt.Errorf("unexpected SELinux decision %q", s)
	}
	v, err := strconv.ParseUint(f[0], 16, 64)
	if err != nil {
		return 0, fmt.Errorf("unexpected SELinux decision %q: %w", s, err)
	}
	return v, nil
}

func readInt(p string) (uint64, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
	if err != nil || v == 0 {
		return 0, fmt.Errorf("%s: unexpected value %q", p, bytes.TrimSpace(b))
	}
	return v, nil
}

// Module returns the CIL policy module granting binder to the given
// domains. Each rule sits in an optional block, so a policy without one of
// the types still loads the rest.
func Module(domains ...string) string {
	var b strings.Builder
	b.WriteString("; lapis: let the Android container use binder (github.com/igos-nusantara/lapis issue #14)\n")
	seen := map[string]bool{}
	for _, d := range domains {
		if d == "" || seen[d] || !validType(d) {
			continue
		}
		seen[d] = true
		fmt.Fprintf(&b, "(optional lapis_binder_%s\n    (allow %s self (binder (%s)))\n)\n", d, d, strings.Join(Perms, " "))
	}
	return b.String()
}

func validType(s string) bool {
	for _, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}

// Ensure installs the policy module when SELinux denies binder to domain
// (empty: the caller's own domain, else DefaultDomain). It does nothing on
// hosts without SELinux or whose policy already allows binder, and reports
// whether it loaded the module. Requires root.
func Ensure(domain string) (bool, error) {
	if !Enabled() {
		return false, nil
	}
	if domain == "" {
		domain = DefaultDomain
		if d, err := CurrentDomain(); err == nil {
			domain = d
		}
	}
	missing, err := BinderAllowed(domain)
	if err != nil {
		return false, err
	}
	if len(missing) == 0 {
		return false, nil
	}
	if err := install(Module(DefaultDomain, domain)); err != nil {
		return false, fmt.Errorf("SELinux denies binder %s to %s: %w", strings.Join(missing, ","), domain, err)
	}
	return true, nil
}

func install(cil string) error {
	dir, err := os.MkdirTemp("", "lapis-selinux-")
	if err != nil {
		return fmt.Errorf("install SELinux module: %w", err)
	}
	defer os.RemoveAll(dir)
	// semodule names the module after the file.
	p := filepath.Join(dir, ModuleName+".cil")
	if err := os.WriteFile(p, []byte(cil), 0o644); err != nil {
		return fmt.Errorf("install SELinux module: %w", err)
	}
	if out, err := runCommand("semodule", "-i", p); err != nil {
		return fmt.Errorf("semodule -i %s: %w: %s", ModuleName, err, firstLine(out))
	}
	return nil
}

// Remove unloads the policy module if it is installed.
func Remove() error {
	if !Enabled() {
		return nil
	}
	out, err := runCommand("semodule", "-l")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("semodule -l: %w: %s", err, firstLine(out))
	}
	if !listed(out) {
		return nil
	}
	if out, err := runCommand("semodule", "-r", ModuleName); err != nil {
		return fmt.Errorf("semodule -r %s: %w: %s", ModuleName, err, firstLine(out))
	}
	return nil
}

// listed reports whether semodule -l output names the lapis module.
func listed(out []byte) bool {
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) > 0 && f[0] == ModuleName {
			return true
		}
	}
	return false
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
