package wlproxy

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// enc builds a Wayland message from uint32/int32/string arguments.
func enc(id uint32, op uint16, vals ...any) []byte {
	var body []byte
	for _, v := range vals {
		switch v := v.(type) {
		case uint32:
			body = le.AppendUint32(body, v)
		case int32:
			body = le.AppendUint32(body, uint32(v))
		case int:
			body = le.AppendUint32(body, uint32(v))
		case string:
			body = le.AppendUint32(body, uint32(len(v)+1))
			body = append(body, v...)
			body = append(body, 0)
			for len(body)%4 != 0 {
				body = append(body, 0)
			}
		}
	}
	m := le.AppendUint32(nil, id)
	m = le.AppendUint32(m, uint32(headerSize+len(body))<<16|uint32(op))
	return append(m, body...)
}

func isApp(id string) bool { return strings.HasPrefix(id, "android.") }

// window sets up registry objects, a window surface (10) with an xdg
// surface (11) and toplevel (12), and one layer subsurface (surface 20)
// with a buffer, committed; it shows once the window surface commits.
func window(t *testing.T, c *conn, appID string) {
	t.Helper()
	for _, m := range [][]byte{
		enc(1, 1, uint32(2)),                        // get_registry -> 2
		enc(2, 0, 1, "wl_compositor", 4, uint32(3)), // bind -> 3
		enc(2, 0, 2, "wl_subcompositor", 1, uint32(4)),
		enc(2, 0, 3, "wp_viewporter", 1, uint32(5)),
		enc(2, 0, 4, "xdg_wm_base", 2, uint32(6)),
		enc(3, 0, uint32(10)),                         // window surface
		enc(6, 2, uint32(11), uint32(10)),             // xdg_surface
		enc(11, 1, uint32(12)),                        // toplevel
		enc(12, 3, appID),                             // set_app_id
		enc(3, 0, uint32(20)),                         // layer surface
		enc(4, 1, uint32(21), uint32(20), uint32(10)), // subsurface 21 of 10
		enc(5, 1, uint32(22), uint32(20)),             // viewport for 20
		enc(21, 1, int32(435), int32(27)),             // set_position
		enc(22, 2, int32(406), int32(722)),            // set_destination
		enc(20, 1, uint32(30), int32(0), int32(0)),    // attach buffer 30
		enc(20, 6), // commit (cached: synchronized)
	} {
		c.request(m)
	}
}

func geometryOf(m []byte) rect {
	a := args(m)
	return rect{a.i32(), a.i32(), a.i32(), a.i32()}
}

func TestGeometryFollowsLayers(t *testing.T) {
	c := newConn(isApp)
	window(t, c, "android.org.example")

	// Before the window's first commit the layer is not shown yet, so
	// hwcomposer's full-display geometry passes.
	out := c.request(enc(11, 3, int32(0), int32(0), int32(1280), int32(800)))
	if len(out) != 1 || geometryOf(out[0]) != (rect{0, 0, 1280, 800}) {
		t.Fatalf("geometry = %+v", geometryOf(out[0]))
	}
	// The commit shows the layer: its extent goes out before the commit.
	out = c.request(enc(10, 6))
	if len(out) != 2 || geometryOf(out[0]) != (rect{435, 27, 406, 722}) {
		t.Fatalf("first commit: %d messages", len(out))
	}
	// hwcomposer's own full-display geometry becomes the app's extent, which
	// the compositor already has.
	if out = c.request(enc(11, 3, int32(0), int32(0), int32(1280), int32(800))); len(out) != 0 {
		t.Fatalf("repeated geometry sent: %+v", geometryOf(out[0]))
	}

	// Moving the layer injects a new geometry before the commit.
	c.request(enc(21, 1, int32(0), int32(28)))
	c.request(enc(22, 2, int32(1280), int32(752)))
	c.request(enc(20, 6))
	out = c.request(enc(10, 6))
	if len(out) != 2 {
		t.Fatalf("expected injected geometry before commit, got %d messages", len(out))
	}
	if id, op := header(out[0]); id != 11 || op != 3 || geometryOf(out[0]) != (rect{0, 28, 1280, 752}) {
		t.Fatalf("injected %d/%d %+v", id, op, geometryOf(out[0]))
	}
	// Unchanged layers: no injection.
	if out = c.request(enc(10, 6)); len(out) != 1 {
		t.Fatalf("unexpected injection: %d messages", len(out))
	}
}

func TestFullUIWindowUntouched(t *testing.T) {
	c := newConn(isApp)
	window(t, c, "Desktop")
	m := enc(11, 3, int32(0), int32(0), int32(1280), int32(800))
	if out := c.request(m); string(out[0]) != string(m) {
		t.Fatal("full-UI geometry was rewritten")
	}
}

func TestConfigureNeutralized(t *testing.T) {
	for _, appID := range []string{"android.org.example", "Desktop"} {
		c := newConn(isApp)
		window(t, c, appID)
		out := c.event(enc(12, 0, int32(75), int32(50), uint32(0)))
		a := args(out[0])
		if w, h := a.i32(), a.i32(); w != 0 || h != 0 {
			t.Fatalf("%s: configure %dx%d, want 0x0", appID, w, h)
		}
	}
}

func TestDeletedIDsForgotten(t *testing.T) {
	c := newConn(isApp)
	window(t, c, "android.org.example")
	c.event(enc(1, 1, uint32(12))) // delete_id(toplevel)
	c.event(enc(1, 1, uint32(11))) // delete_id(xdg_surface)
	// Id 11 reused for something else must not be treated as a window.
	c.request(enc(3, 0, uint32(11)))
	m := enc(11, 3, int32(1), int32(2), int32(3), int32(4))
	if out := c.request(m); string(out[0]) != string(m) {
		t.Fatal("stale xdg_surface state used after delete_id")
	}
}

// TestRelay runs the proxy between a fake client and compositor over unix
// sockets, including a file descriptor and a message split across writes.
func TestRelay(t *testing.T) {
	dir := t.TempDir()
	upPath := filepath.Join(dir, "compositor")
	compositor, err := net.ListenUnix("unix", &net.UnixAddr{Name: upPath, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer compositor.Close()
	l, err := Listen(filepath.Join(dir, "proxy"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Serve(ctx, l, upPath, Options{IsApp: isApp})

	client, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: filepath.Join(dir, "proxy"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := compositor.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	// A request carrying an fd, then a message written in two halves.
	f, _ := os.CreateTemp(dir, "fd")
	f.WriteString("buffer")
	attach := enc(10, 1, uint32(30), int32(0), int32(0))
	if _, _, err := client.WriteMsgUnix(attach, unix.UnixRights(int(f.Fd())), nil); err != nil {
		t.Fatal(err)
	}
	geo := enc(1, 1, uint32(2))
	client.Write(geo[:5])
	time.Sleep(50 * time.Millisecond)
	client.Write(geo[5:])

	server.SetReadDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, 0, 64)
	var fds []int
	for len(got) < len(attach)+len(geo) {
		b := make([]byte, 64)
		oob := make([]byte, unix.CmsgSpace(4*maxFDs))
		n, oobn, _, _, err := server.ReadMsgUnix(b, oob)
		if err != nil {
			t.Fatal(err)
		}
		fds = append(fds, parseFDs(oob[:oobn])...)
		got = append(got, b[:n]...)
	}
	if string(got) != string(attach)+string(geo) {
		t.Fatalf("relayed bytes differ")
	}
	if len(fds) != 1 {
		t.Fatalf("fds = %v, want one", fds)
	}
	buf := make([]byte, 6)
	if n, _ := unix.Pread(fds[0], buf, 0); string(buf[:n]) != "buffer" {
		t.Fatalf("fd content %q", buf[:n])
	}
	unix.Close(fds[0])
}

func TestResizeFollowsCompositor(t *testing.T) {
	type call struct {
		app       string
		cur, want Size
	}
	calls := make(chan call, 4)
	c := newConn(isApp)
	c.resize = func(app string, cur, want Size) { calls <- call{app, cur, want} }
	window(t, c, "android.org.example")
	c.request(enc(10, 6)) // geometry known

	// A floating WM's placeholder size is ignored.
	c.event(enc(12, 0, int32(75), int32(50), uint32(0)))
	// A burst of sizes (interactive resize): only the last one counts.
	c.event(enc(12, 0, int32(500), int32(600), uint32(0)))
	c.event(enc(12, 0, int32(640), int32(778), uint32(0)))
	select {
	case got := <-calls:
		if got.app != "android.org.example" || got.cur != (Size{406, 722}) || got.want != (Size{640, 778}) {
			t.Fatalf("resize call %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no resize requested")
	}
	select {
	case got := <-calls:
		t.Fatalf("unexpected second resize %+v", got)
	case <-time.After(400 * time.Millisecond):
	}

	// A size matching the window is not a resize.
	c.event(enc(12, 0, int32(408), int32(720), uint32(0)))
	select {
	case got := <-calls:
		t.Fatalf("resize for an unchanged size: %+v", got)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestResizeWaitsForGeometry(t *testing.T) {
	calls := make(chan Size, 2)
	c := newConn(isApp)
	c.resize = func(_ string, _, want Size) { calls <- want }
	window(t, c, "android.org.example")
	// Tiling WMs send the tile size before the window has geometry.
	c.event(enc(12, 0, int32(640), int32(778), uint32(0)))
	time.Sleep(300 * time.Millisecond)
	select {
	case w := <-calls:
		t.Fatalf("resized before geometry was known: %+v", w)
	default:
	}
	c.request(enc(10, 6)) // first commit: geometry becomes known
	select {
	case w := <-calls:
		if w != (Size{640, 778}) {
			t.Fatalf("want %+v", w)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending tile size never applied")
	}
}

func TestGeometryEchoIsNotAResize(t *testing.T) {
	calls := make(chan Size, 2)
	c := newConn(isApp)
	c.resize = func(_ string, _, want Size) { calls <- want }
	// A new window: no layers yet, so the display-sized geometry passes.
	for _, m := range [][]byte{
		enc(1, 1, uint32(2)),
		enc(2, 0, 1, "wl_compositor", 4, uint32(3)),
		enc(2, 0, 2, "wl_subcompositor", 1, uint32(4)),
		enc(2, 0, 3, "wp_viewporter", 1, uint32(5)),
		enc(2, 0, 4, "xdg_wm_base", 2, uint32(6)),
		enc(3, 0, uint32(10)),
		enc(6, 2, uint32(11), uint32(10)),
		enc(11, 1, uint32(12)),
		enc(12, 3, "android.org.example"),
	} {
		c.request(m)
	}
	c.request(enc(11, 3, int32(0), int32(0), int32(1280), int32(800)))
	// The compositor echoes it; then the app's layers appear.
	c.event(enc(12, 0, int32(1280), int32(800), uint32(0)))
	c.request(enc(3, 0, uint32(20)))
	c.request(enc(4, 1, uint32(21), uint32(20), uint32(10)))
	c.request(enc(5, 1, uint32(22), uint32(20)))
	c.request(enc(21, 1, int32(424), int32(54)))
	c.request(enc(22, 2, int32(480), int32(732)))
	c.request(enc(10, 6))
	select {
	case w := <-calls:
		t.Fatalf("echo of the initial geometry taken as resize to %+v", w)
	case <-time.After(500 * time.Millisecond):
	}
}

// layer adds a committed layer subsurface (surface sid, subsurface sid+1,
// viewport sid+2) to window surface 10.
func layer(c *conn, sid uint32, x, y, w, h int32) {
	for _, m := range [][]byte{
		enc(3, 0, sid),
		enc(4, 1, sid+1, sid, uint32(10)),
		enc(5, 1, sid+2, sid),
		enc(sid+1, 1, x, y),
		enc(sid+2, 2, w, h),
		enc(sid, 1, uint32(99), int32(0), int32(0)),
		enc(sid, 6),
	} {
		c.request(m)
	}
}

func TestHiddenLayerIgnored(t *testing.T) {
	c := newConn(isApp)
	window(t, c, "android.org.example")
	layer(c, 40, 0, 0, 1280, 800) // e.g. a full-screen layer
	out := c.request(enc(10, 6))
	if len(out) != 2 || geometryOf(out[0]) != (rect{0, 0, 1280, 800}) {
		t.Fatalf("both layers: %d messages", len(out))
	}
	// hwcomposer hides it by attaching a null buffer.
	c.request(enc(40, 1, uint32(0), int32(0), int32(0)))
	c.request(enc(40, 6))
	out = c.request(enc(10, 6))
	if len(out) != 2 || geometryOf(out[0]) != (rect{435, 27, 406, 722}) {
		t.Fatalf("hidden layer counted: %d messages", len(out))
	}
	// Frames with nothing changed send no geometry.
	for range 3 {
		c.request(enc(40, 6))
		if out = c.request(enc(10, 6)); len(out) != 1 {
			t.Fatalf("geometry resent on an unchanged frame")
		}
	}
}

func TestLayerStateDoubleBuffered(t *testing.T) {
	c := newConn(isApp)
	window(t, c, "android.org.example")
	c.request(enc(10, 6))
	// Position and destination sent but not yet committed: no change.
	c.request(enc(21, 1, int32(0), int32(0)))
	c.request(enc(22, 2, int32(640), int32(400)))
	if out := c.request(enc(10, 6)); len(out) != 2 || geometryOf(out[0]) != (rect{0, 0, 406, 722}) {
		// The position is the parent's state and applies now; the
		// destination waits for the layer's own commit.
		t.Fatalf("parent commit: %d messages %+v", len(out), geometryOf(out[0]))
	}
	// The layer commits: synchronized, so it shows on the parent's commit.
	if out := c.request(enc(20, 6)); len(out) != 1 {
		t.Fatalf("layer commit changed the geometry")
	}
	if out := c.request(enc(10, 6)); len(out) != 2 || geometryOf(out[0]) != (rect{0, 0, 640, 400}) {
		t.Fatalf("after both commits: %d messages", len(out))
	}
	// A desynchronized layer's state applies on its own commit.
	c.request(enc(21, 5))
	c.request(enc(22, 2, int32(320), int32(200)))
	c.request(enc(20, 6))
	if out := c.request(enc(10, 6)); len(out) != 2 || geometryOf(out[0]) != (rect{0, 0, 320, 200}) {
		t.Fatalf("desynchronized layer: %d messages", len(out))
	}
}

// fakeClock replaces now for a test.
func fakeClock(t *testing.T) *time.Time {
	t.Helper()
	clock := time.Now()
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	return &clock
}

func TestDeclinedResizeNotRepeated(t *testing.T) {
	clock := fakeClock(t)
	c := newConn(isApp)
	window(t, c, "android.org.example")
	c.request(enc(10, 6)) // geometry 406x722
	cur := Size{406, 722}
	want := Size{1920, 1080} // maximized

	if !c.shouldAsk(11, cur, want) {
		t.Fatal("first request not sent")
	}
	// The game keeps its size; the compositor sends the maximized size again.
	for range 5 {
		*clock = clock.Add(time.Second)
		if c.shouldAsk(11, cur, want) {
			t.Fatal("declined size asked for again")
		}
	}
	// After the backoff it is tried once more.
	*clock = clock.Add(declineBackoff)
	if !c.shouldAsk(11, cur, want) {
		t.Fatal("not retried after the backoff")
	}
	// A different size is asked for at once.
	if !c.shouldAsk(11, cur, Size{1280, 720}) {
		t.Fatal("new size not requested")
	}
	// So is going back to the first one.
	if !c.shouldAsk(11, cur, want) {
		t.Fatal("changed size not requested")
	}
}

func TestHonoredResizeLoopCapped(t *testing.T) {
	clock := fakeClock(t)
	c := newConn(isApp)
	window(t, c, "android.org.example")
	c.request(enc(10, 6))
	cur, want := Size{406, 722}, Size{1280, 800}
	asks := 0
	for range 10 {
		*clock = clock.Add(time.Second)
		if c.shouldAsk(11, cur, want) {
			asks++
		}
		// The app takes the size, then reverts it.
		c.setGeometry(11, rect{0, 0, want.W, want.H})
		c.setGeometry(11, rect{0, 0, cur.W, cur.H})
	}
	if asks != maxRepeats {
		t.Fatalf("asked %d times, want %d", asks, maxRepeats)
	}
	*clock = clock.Add(repeatWindow)
	if !c.shouldAsk(11, cur, want) {
		t.Fatal("not retried after the repeat window")
	}
}

func TestSettledSizeNotAsked(t *testing.T) {
	fakeClock(t)
	c := newConn(isApp)
	window(t, c, "android.org.example")
	c.request(enc(10, 6))
	if c.shouldAsk(11, Size{406, 722}, Size{408, 720}) {
		t.Fatal("asked for the current size")
	}
}

// A configure that arrives before the first buffer must still be applied
// when the first layer extent equals the pass-through geometry (a
// full-screen layer at 0,0), even though no set_window_geometry goes out.
func TestPendingResizeAppliedWhenGeometryUnchanged(t *testing.T) {
	calls := make(chan [2]Size, 2)
	c := newConn(isApp)
	c.resize = func(_ string, cur, want Size) { calls <- [2]Size{cur, want} }
	for _, m := range [][]byte{
		enc(1, 1, uint32(2)),
		enc(2, 0, 1, "wl_compositor", 4, uint32(3)),
		enc(2, 0, 2, "wl_subcompositor", 1, uint32(4)),
		enc(2, 0, 3, "wp_viewporter", 1, uint32(5)),
		enc(2, 0, 4, "xdg_wm_base", 2, uint32(6)),
		enc(3, 0, uint32(10)),
		enc(6, 2, uint32(11), uint32(10)),
		enc(11, 1, uint32(12)),
		enc(12, 3, "android.org.example"),
	} {
		c.request(m)
	}
	c.event(enc(12, 0, int32(1920), int32(1080), uint32(0))) // e.g. maximized
	c.request(enc(11, 3, int32(0), int32(0), int32(1280), int32(800)))
	// The configure's timer fires before the first buffer and finds no
	// geometry yet.
	time.Sleep(2 * resizeDelay)
	layer(c, 40, 0, 0, 1280, 800)
	for _, m := range c.request(enc(10, 6)) {
		if op := le.Uint32(m[4:]) & 0xffff; le.Uint32(m) == 11 && op == 3 {
			t.Fatalf("unchanged geometry resent: %+v", geometryOf(m))
		}
	}
	select {
	case got := <-calls:
		if got != [2]Size{{1280, 800}, {1920, 1080}} {
			t.Fatalf("resize call %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending resize lost")
	}
}
