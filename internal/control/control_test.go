package control

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/igos-nusantara/lapis/internal/api"
)

func TestFitTask(t *testing.T) {
	disp := []int{0, 0, 1280, 752}
	for _, c := range []struct {
		name           string
		l, tp, r, b    int
		w, h           int
		wl, wt, wr, wb int
	}{
		// A maximized task shrinks to a 640 tile and moves up to stay on
		// the display.
		{"tile", 0, 28, 1280, 780, 640, 778, 0, 0, 640, 752},
		// A phone window grows by the drag and keeps its place.
		{"grow", 424, 54, 864, 746, 700, 600, 424, 54, 1124, 654},
		// Growing past the right edge moves the task left.
		{"edge", 900, 54, 1200, 600, 640, 586, 640, 54, 1280, 640},
		// Never below the minimum or above the display.
		{"tiny", 0, 0, 640, 400, 120, 90, 0, 0, 200, 200},
		{"huge", 0, 0, 640, 400, 3000, 3000, 0, 0, 1280, 752},
	} {
		l, tp, r, b := fitTask(c.l, c.tp, c.r, c.b, api.Request{ToWidth: c.w, ToHeight: c.h}, disp)
		if l != c.wl || tp != c.wt || r != c.wr || b != c.wb {
			t.Errorf("%s: got [%d,%d][%d,%d], want [%d,%d][%d,%d]", c.name, l, tp, r, b, c.wl, c.wt, c.wr, c.wb)
		}
	}
}

func TestParsePackages(t *testing.T) {
	out := "package:org.fdroid.fdroid versionCode:1021050\n" +
		"package:com.example.app versionCode:7\n" +
		"WARNING: linker noise\n" +
		"package:bad versionCode:1\n"
	got := parsePackages(out)
	want := []api.Package{{Package: "org.fdroid.fdroid", VersionCode: 1021050}, {Package: "com.example.app", VersionCode: 7}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("package %d: got %v, want %v", i, got[i], want[i])
		}
	}
}

// socketpair returns both ends of a connected unix stream socket.
func socketpair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	conn := func(fd int) *net.UnixConn {
		f := os.NewFile(uintptr(fd), "socketpair")
		defer f.Close()
		c, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c.(*net.UnixConn)
	}
	return conn(fds[0]), conn(fds[1])
}

func TestRequestFDRoundTrip(t *testing.T) {
	apk := filepath.Join(t.TempDir(), "app.apk")
	if err := os.WriteFile(apk, []byte("PK-apk"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(apk)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// The client's offset must not matter to the service.
	f.Seek(3, io.SeekStart)

	client, server := socketpair(t)
	if err := writeRequest(client, api.Request{Op: api.OpInstall}, f); err != nil {
		t.Fatal(err)
	}
	req, got, err := readRequest(server)
	if err != nil {
		t.Fatal(err)
	}
	if req.Op != api.OpInstall || got == nil {
		t.Fatalf("got op %q, file %v", req.Op, got)
	}
	defer got.Close()
	size, err := checkAPK(got)
	if err != nil || size != 6 {
		t.Fatalf("checkAPK: size %d, %v", size, err)
	}
	data, err := io.ReadAll(io.NewSectionReader(got, 0, size))
	if err != nil || string(data) != "PK-apk" {
		t.Fatalf("read %q, %v", data, err)
	}

	// A plain request carries no descriptor, and an install without one
	// is refused with a clear message.
	if err := writeRequest(client, api.Request{Op: api.OpStatus, Package: strings.Repeat("a", 200<<10)}, nil); err != nil {
		t.Fatal(err)
	}
	req, got, err = readRequest(server)
	if err != nil || req.Op != api.OpStatus || got != nil || len(req.Package) != 200<<10 {
		t.Fatalf("plain request: op %q, file %v, %v", req.Op, got, err)
	}
	if _, err := checkAPK(nil); err == nil || !strings.Contains(err.Error(), "no APK file") {
		t.Errorf("checkAPK(nil): %v", err)
	}
}

func TestReadRequestRejects(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// Two descriptors.
	client, server := socketpair(t)
	if _, _, err := client.WriteMsgUnix([]byte("{\"op\":\"install\"}\n"), unix.UnixRights(int(f.Fd()), int(f.Fd())), nil); err != nil {
		t.Fatal(err)
	}
	if _, got, err := readRequest(server); err == nil {
		got.Close()
		t.Error("two descriptors accepted")
	}

	// A connection closed mid-request.
	client, server = socketpair(t)
	client.Write([]byte(`{"op":`))
	client.CloseWrite()
	if _, _, err := readRequest(server); err == nil {
		t.Error("truncated request accepted")
	}
}

func TestCheckAPK(t *testing.T) {
	dir := t.TempDir()
	apk := filepath.Join(dir, "app.apk")
	if err := os.WriteFile(apk, []byte("PK"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "pipe.apk")
	if err := unix.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	open := func(path string, flags int) *os.File {
		fd, err := unix.Open(path, flags|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		f := os.NewFile(uintptr(fd), path)
		t.Cleanup(func() { f.Close() })
		return f
	}
	if size, err := checkAPK(open(apk, unix.O_RDONLY)); err != nil || size != 2 {
		t.Errorf("own APK: size %d, %v", size, err)
	}
	for name, f := range map[string]*os.File{
		"directory":  open(dir, unix.O_RDONLY),
		"fifo":       open(fifo, unix.O_RDONLY|unix.O_NONBLOCK),
		"write-only": open(apk, unix.O_WRONLY),
		"O_PATH":     open(apk, unix.O_PATH),
	} {
		if _, err := checkAPK(f); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestInstallError(t *testing.T) {
	const abis = "Failure [INSTALL_FAILED_NO_MATCHING_ABIS: Failed to extract native libraries, res=-113]"
	for _, c := range []struct {
		name, result, translation string
		want, notWant             []string
	}{
		{"other failure", "Failure [INSTALL_FAILED_INSUFFICIENT_STORAGE]", "",
			[]string{"install failed: Failure [INSTALL_FAILED_INSUFFICIENT_STORAGE]"}, []string{"extras", "ARM"}},
		{"no translation", abis, "",
			[]string{abis, "no ARM translation layer is installed", "sudo lapis extras install libhoudini", "libndk", "lapis restart"}, nil},
		{"translation installed", abis, "libndk",
			[]string{abis, "libndk is installed", "lapis restart", "ro.product.cpu.abilist"}, []string{"extras install"}},
	} {
		err := installError(c.result, c.translation)
		if err == nil {
			t.Fatalf("%s: nil error", c.name)
		}
		msg := err.Error()
		for _, w := range c.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: %q does not contain %q", c.name, msg, w)
			}
		}
		for _, w := range c.notWant {
			if strings.Contains(msg, w) {
				t.Errorf("%s: %q contains %q", c.name, msg, w)
			}
		}
	}
}
