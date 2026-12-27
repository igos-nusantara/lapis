// Package wlproxy sits between Android's hwcomposer and the host Wayland
// compositor and makes each app window as large as the app.
//
// The images' hwcomposer gives every app window the size of the whole
// Android display: a transparent toplevel whose window geometry is the
// display, with the app's layers as subsurfaces at their display
// positions. The proxy rewrites the window geometry of app windows to the
// bounding box of their layers, so compositors place, tile and decorate
// the app itself. It also turns size suggestions from the compositor
// (xdg_toplevel.configure) into "client decides", because the hwcomposer
// would otherwise resize the whole Android display to the size of one
// window. Buffers are passed through as file descriptors; no
// pixels are copied.
package wlproxy

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

var le = binary.LittleEndian

// debug logs the window messages the proxy looks at (LAPIS_WAYLAND_DEBUG=1).
var debug = os.Getenv("LAPIS_WAYLAND_DEBUG") == "1"

const (
	maxFDs     = 28 // libwayland's per-message limit
	headerSize = 8
	displayID  = 1
)

// Interfaces the proxy follows.
const (
	ifCompositor    = "wl_compositor"
	ifSubcompositor = "wl_subcompositor"
	ifViewporter    = "wp_viewporter"
	ifWmBase        = "xdg_wm_base"
	ifRegistry      = "wl_registry"
	ifSurface       = "wl_surface"
	ifSubsurface    = "wl_subsurface"
	ifViewport      = "wp_viewport"
	ifXdgSurface    = "xdg_surface"
	ifToplevel      = "xdg_toplevel"
)

// IsAppWindow decides which toplevels are app windows (by app id).
type IsAppWindow func(appID string) bool

// Size is a width and height in compositor (logical) pixels.
type Size struct{ W, H int32 }

// ResizeFunc asks Android to resize an app so its window goes from cur to
// want. It is called outside the proxy's locks.
type ResizeFunc func(appID string, cur, want Size)

// Options configures the proxy.
type Options struct {
	IsApp IsAppWindow
	// Resize, when set, makes app windows follow the size the compositor
	// asks for (user resize, tiling, maximize).
	Resize ResizeFunc
}

const (
	// Requests below this are a floating WM's placeholder (e.g. 75x50),
	// not a real window size.
	minRequest = 200
	// A request this close to the current size needs no resize.
	sizeSlack = 6
	// Interactive resizes send a stream of sizes; act on the last one.
	resizeDelay = 200 * time.Millisecond
	// Compositors answer a new window geometry with a configure of the
	// same size; such echoes within this window are not resize requests.
	echoWindow = 1500 * time.Millisecond
	// A size Android did not take is not asked for again this soon:
	// fixed-size and size-compat games keep their size, and a maximized
	// window's compositor re-sends its size on every new geometry, so
	// asking again makes the game recreate its surface over and over.
	declineBackoff = 10 * time.Second
	// Even sizes Android takes are asked for at most this often per
	// window: an app that takes a size and then reverts it would loop too.
	maxRepeats   = 3
	repeatWindow = time.Minute
)

// now is time.Now; tests replace it.
var now = time.Now

type sentSize struct {
	size Size
	at   time.Time
}

// Serve accepts Android's connections on listener and relays each one to
// the compositor socket at upstream until ctx ends.
func Serve(ctx context.Context, listener *net.UnixListener, upstream string, opts Options) error {
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	for {
		down, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		up, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: upstream, Net: "unix"})
		if err != nil {
			slog.Warn("wayland proxy: compositor unreachable", "err", err)
			down.Close()
			continue
		}
		c := newConn(opts.IsApp)
		c.resize = opts.Resize
		go c.pump(down, up, c.request)
		go c.pump(up, down, c.event)
	}
}

type point struct{ x, y int32 }
type size struct{ w, h int32 }
type rect struct{ x, y, w, h int32 }

type subsurface struct{ surface, parent uint32 }

// layerState is the committed state of a surface the window geometry
// depends on.
type layerState struct {
	buffer  bool // a non-null buffer is attached
	hasDest bool // the viewport has a destination size
	dest    size
}

// pendingState is surface state sent but not yet committed (or, for a
// synchronized subsurface, committed but waiting for its parent's commit).
type pendingState struct {
	bufferSet, buffer bool
	destSet, hasDest  bool
	dest              size
}

func (p *pendingState) merge(q *pendingState) {
	if q.bufferSet {
		p.bufferSet, p.buffer = true, q.buffer
	}
	if q.destSet {
		p.destSet, p.hasDest, p.dest = true, q.hasDest, q.dest
	}
}

func (l *layerState) apply(p *pendingState) {
	if p == nil {
		return
	}
	if p.bufferSet {
		l.buffer = p.buffer
	}
	if p.destSet {
		l.hasDest, l.dest = p.hasDest, p.dest
	}
}

// ask is the last size requested from Android for a window.
type ask struct {
	want          Size
	first, last   time.Time
	count         int
	honored       bool // the window reached want since the last request
	loggedSkipped bool
}

// conn holds the object state of one client connection.
type conn struct {
	isApp  IsAppWindow
	resize ResizeFunc

	mu          sync.Mutex
	iface       map[uint32]string        // client object id -> interface
	subsurfaces map[uint32]subsurface    // wl_subsurface id
	subOf       map[uint32]uint32        // wl_surface id -> its wl_subsurface id
	desync      map[uint32]bool          // wl_subsurface id -> desynchronized
	position    map[uint32]point         // wl_subsurface id -> committed position
	posPending  map[uint32]point         // wl_subsurface id -> position for the parent's next commit
	viewportOf  map[uint32]uint32        // wp_viewport id -> wl_surface id
	layer       map[uint32]layerState    // wl_surface id -> committed state
	pend        map[uint32]*pendingState // wl_surface id -> state not yet committed
	cached      map[uint32]*pendingState // wl_surface id -> committed, waiting for the parent (synchronized subsurface)
	xdgOf       map[uint32]uint32        // wl_surface id -> xdg_surface id
	surfaceOf   map[uint32]uint32        // xdg_surface id -> wl_surface id
	toplevelOf  map[uint32]uint32        // xdg_toplevel id -> xdg_surface id
	appWindow   map[uint32]bool          // xdg_surface id -> is an app window
	sent        map[uint32]rect          // xdg_surface id -> app geometry last computed
	onServer    map[uint32]rect          // xdg_surface id -> geometry the compositor last got
	appIDOf     map[uint32]string        // xdg_surface id -> app id
	want        map[uint32]Size          // xdg_surface id -> size the compositor asked for
	pending     map[uint32]bool          // xdg_surface id -> want not yet acted on
	recent      map[uint32][]sentSize    // xdg_surface id -> geometries sent lately
	asked       map[uint32]*ask          // xdg_surface id -> last size asked of Android
	timers      map[uint32]*time.Timer
}

func newConn(isApp IsAppWindow) *conn {
	return &conn{
		isApp:       isApp,
		iface:       map[uint32]string{displayID: "wl_display"},
		subsurfaces: map[uint32]subsurface{},
		subOf:       map[uint32]uint32{},
		desync:      map[uint32]bool{},
		position:    map[uint32]point{},
		posPending:  map[uint32]point{},
		viewportOf:  map[uint32]uint32{},
		layer:       map[uint32]layerState{},
		pend:        map[uint32]*pendingState{},
		cached:      map[uint32]*pendingState{},
		xdgOf:       map[uint32]uint32{},
		surfaceOf:   map[uint32]uint32{},
		toplevelOf:  map[uint32]uint32{},
		appWindow:   map[uint32]bool{},
		sent:        map[uint32]rect{},
		onServer:    map[uint32]rect{},
		appIDOf:     map[uint32]string{},
		want:        map[uint32]Size{},
		pending:     map[uint32]bool{},
		recent:      map[uint32][]sentSize{},
		asked:       map[uint32]*ask{},
		timers:      map[uint32]*time.Timer{},
	}
}

// pump copies messages from src to dst, letting rewrite change, drop or
// add messages. File descriptors travel with the bytes they arrived with,
// which keeps them ahead of or alongside their messages.
func (c *conn) pump(src, dst *net.UnixConn, rewrite func([]byte) [][]byte) {
	defer src.Close()
	defer dst.Close()
	buf := make([]byte, 0, 1<<16)
	data := make([]byte, 1<<16)
	oob := make([]byte, unix.CmsgSpace(4*maxFDs*2))
	var fds []int
	for {
		n, oobn, _, _, err := src.ReadMsgUnix(data, oob)
		n, oobn = max(n, 0), max(oobn, 0) // negative on some errors
		if oobn > 0 {
			fds = append(fds, parseFDs(oob[:oobn])...)
		}
		buf = append(buf, data[:n]...)
		// Forward every complete message.
		var out []byte
		for len(buf) >= headerSize {
			sz := int(le.Uint32(buf[4:]) >> 16)
			if sz < headerSize || sz > len(buf) {
				break
			}
			for _, m := range rewrite(buf[:sz]) {
				out = append(out, m...)
			}
			buf = buf[sz:]
		}
		// File descriptors wait for the next complete message.
		if len(out) > 0 {
			if werr := writeMsg(dst, out, fds); werr != nil {
				closeFDs(fds)
				return
			}
			closeFDs(fds)
			fds = nil
		}
		buf = append(buf[:0:0], buf...)
		if err != nil {
			closeFDs(fds)
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				slog.Debug("wayland proxy", "err", err)
			}
			return
		}
	}
}

func parseFDs(oob []byte) []int {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return nil
	}
	var fds []int
	for _, m := range msgs {
		if f, err := unix.ParseUnixRights(&m); err == nil {
			fds = append(fds, f...)
		}
	}
	return fds
}

// writeMsg sends data with fds attached, at most maxFDs per sendmsg; when
// more are pending, each batch rides on a single byte of the data.
func writeMsg(dst *net.UnixConn, data []byte, fds []int) error {
	for len(fds) > 0 {
		if len(data) == 0 {
			return errors.New("file descriptors without data")
		}
		chunk := fds[:min(len(fds), maxFDs)]
		part := data
		if len(fds) > len(chunk) {
			part = data[:1]
		}
		n, _, err := dst.WriteMsgUnix(part, unix.UnixRights(chunk...), nil)
		if err != nil {
			return err
		}
		data, fds = data[n:], fds[len(chunk):]
	}
	if len(data) > 0 {
		_, err := dst.Write(data)
		return err
	}
	return nil
}

func closeFDs(fds []int) {
	for _, fd := range fds {
		unix.Close(fd)
	}
}

// reader decodes message arguments.
type reader struct {
	b   []byte
	pos int
	ok  bool
}

func args(msg []byte) *reader { return &reader{b: msg, pos: headerSize, ok: true} }

func (r *reader) u32() uint32 {
	if r.pos+4 > len(r.b) {
		r.ok = false
		return 0
	}
	v := le.Uint32(r.b[r.pos:])
	r.pos += 4
	return v
}

func (r *reader) i32() int32 { return int32(r.u32()) }

func (r *reader) str() string {
	n := int(r.u32())
	if n == 0 || r.pos+n > len(r.b) {
		r.ok = n == 0
		return ""
	}
	s := string(r.b[r.pos : r.pos+n-1])
	r.pos += (n + 3) &^ 3
	return s
}

func header(msg []byte) (id uint32, opcode uint16) {
	return le.Uint32(msg), uint16(le.Uint32(msg[4:]) & 0xffff)
}

func message(id uint32, opcode uint16, vals ...int32) []byte {
	m := make([]byte, headerSize+4*len(vals))
	le.PutUint32(m, id)
	le.PutUint32(m[4:], uint32(len(m))<<16|uint32(opcode))
	for i, v := range vals {
		le.PutUint32(m[headerSize+4*i:], uint32(v))
	}
	return m
}

// request handles one client-to-compositor message.
func (c *conn) request(msg []byte) [][]byte {
	id, op := header(msg)
	a := args(msg)
	c.mu.Lock()
	defer c.mu.Unlock()

	switch c.iface[id] {
	case "wl_display":
		if op == 1 { // get_registry
			c.iface[a.u32()] = ifRegistry
		}
	case ifRegistry:
		if op == 0 { // bind(name, interface, version, new_id)
			a.u32()
			name := a.str()
			a.u32()
			if newID := a.u32(); a.ok {
				c.iface[newID] = name
			}
		}
	case ifCompositor:
		if op == 0 { // create_surface
			c.iface[a.u32()] = ifSurface
		}
	case ifSubcompositor:
		if op == 1 { // get_subsurface(new_id, surface, parent)
			newID, surface, parent := a.u32(), a.u32(), a.u32()
			if a.ok {
				c.iface[newID] = ifSubsurface
				c.subsurfaces[newID] = subsurface{surface, parent}
				c.subOf[surface] = newID
			}
		}
	case ifSubsurface:
		switch op {
		case 0: // destroy (takes effect at once)
			c.dropSubsurface(id)
		case 1: // set_position: applied on the parent's next commit
			x, y := a.i32(), a.i32()
			if a.ok {
				c.posPending[id] = point{x, y}
			}
		case 4: // set_sync
			delete(c.desync, id)
		case 5: // set_desync
			c.desync[id] = true
		}
	case ifViewporter:
		if op == 1 { // get_viewport(new_id, surface)
			newID, surface := a.u32(), a.u32()
			if a.ok {
				c.iface[newID] = ifViewport
				c.viewportOf[newID] = surface
			}
		}
	case ifViewport:
		switch op {
		case 0: // destroy: the surface loses its destination on its next commit
			if s, ok := c.viewportOf[id]; ok {
				p := c.pendingOf(s)
				p.destSet, p.hasDest = true, false
			}
			delete(c.viewportOf, id)
		case 2: // set_destination: applied on the surface's next commit
			w, h := a.i32(), a.i32()
			if s, ok := c.viewportOf[id]; ok && a.ok {
				p := c.pendingOf(s)
				p.destSet, p.hasDest, p.dest = true, w > 0 && h > 0, size{w, h}
			}
		}
	case ifWmBase:
		if op == 2 { // get_xdg_surface(new_id, surface)
			newID, surface := a.u32(), a.u32()
			if a.ok {
				c.iface[newID] = ifXdgSurface
				c.xdgOf[surface] = newID
				c.surfaceOf[newID] = surface
			}
		}
	case ifXdgSurface:
		switch op {
		case 1: // get_toplevel(new_id)
			if newID := a.u32(); a.ok {
				c.iface[newID] = ifToplevel
				c.toplevelOf[newID] = id
			}
		case 3: // set_window_geometry: use the layers' extent for app windows
			if c.appWindow[id] {
				if r, ok := c.bounds(c.surfaceOf[id]); ok {
					return c.setGeometry(id, r)
				}
				// No layers yet: the display-sized geometry goes out as is;
				// remember it so its echo is not taken for a resize.
				x, y := a.i32(), a.i32()
				if w, h := a.i32(), a.i32(); a.ok {
					c.onServer[id] = rect{x, y, w, h}
					c.remember(id, rect{0, 0, w, h})
				}
			}
		}
	case ifToplevel:
		if op == 3 { // set_app_id
			if appID := a.str(); a.ok {
				c.appWindow[c.toplevelOf[id]] = c.isApp(appID)
				c.appIDOf[c.toplevelOf[id]] = appID
				if debug {
					slog.Info("wayland: app id", "toplevel", id, "app_id", appID, "app", c.isApp(appID))
				}
			}
		}
	case ifSurface:
		switch op {
		case 1: // attach(buffer, x, y): a null buffer hides the layer
			if buf := a.u32(); a.ok {
				p := c.pendingOf(id)
				p.bufferSet, p.buffer = true, buf != 0
			}
		case 6: // commit: keep the geometry in step with the layers
			c.commit(id)
			if xdg, ok := c.xdgOf[id]; ok && c.appWindow[xdg] {
				if r, ok := c.bounds(id); ok {
					return append(c.setGeometry(xdg, r), msg)
				}
			}
		}
	}
	return [][]byte{msg}
}

// event handles one compositor-to-client message.
func (c *conn) event(msg []byte) [][]byte {
	id, op := header(msg)
	c.mu.Lock()
	defer c.mu.Unlock()

	switch {
	case id == displayID && op == 1: // delete_id
		c.forget(args(msg).u32())
	case c.iface[id] == ifToplevel && op == 0: // configure(width, height, states)
		if debug {
			a := args(msg)
			slog.Info("wayland: configure", "toplevel", id, "w", a.i32(), "h", a.i32(), "app", c.appWindow[c.toplevelOf[id]])
		}
		if len(msg) >= headerSize+8 {
			xdg := c.toplevelOf[id]
			if a := args(msg); c.appWindow[xdg] && c.resize != nil {
				if w, h := a.i32(), a.i32(); w >= minRequest && h >= minRequest && !c.isEcho(xdg, Size{w, h}) {
					c.want[xdg] = Size{w, h}
					c.pending[xdg] = true
					c.schedule(xdg)
				}
			}
			// The hwcomposer resizes the whole Android display to any
			// suggested window size (on its first window that is a
			// floating WM's minimum, e.g. 75x50). Let Android keep the
			// output size; windows size themselves.
			out := append([]byte(nil), msg...)
			le.PutUint32(out[headerSize:], 0)
			le.PutUint32(out[headerSize+4:], 0)
			return [][]byte{out}
		}
	}
	return [][]byte{msg}
}

// forget drops everything known about a deleted object id.
func (c *conn) forget(id uint32) {
	switch c.iface[id] {
	case ifSurface:
		delete(c.layer, id)
		delete(c.pend, id)
		delete(c.cached, id)
		delete(c.xdgOf, id)
	case ifXdgSurface:
		delete(c.xdgOf, c.surfaceOf[id])
		delete(c.surfaceOf, id)
		delete(c.appWindow, id)
		delete(c.sent, id)
		delete(c.onServer, id)
		delete(c.asked, id)
		delete(c.appIDOf, id)
		delete(c.want, id)
		delete(c.pending, id)
		delete(c.recent, id)
		if t := c.timers[id]; t != nil {
			t.Stop()
			delete(c.timers, id)
		}
	case ifToplevel:
		delete(c.toplevelOf, id)
	case ifSubsurface:
		c.dropSubsurface(id)
	case ifViewport:
		delete(c.viewportOf, id)
	}
	delete(c.iface, id)
}

// pendingOf returns the uncommitted state of a surface. Called with c.mu held.
func (c *conn) pendingOf(surface uint32) *pendingState {
	p := c.pend[surface]
	if p == nil {
		p = &pendingState{}
		c.pend[surface] = p
	}
	return p
}

// commit applies a surface's double-buffered state the way the compositor
// does: a synchronized subsurface's commit is cached until its parent
// commits, and subsurface positions take effect on the parent's commit.
// Called with c.mu held.
func (c *conn) commit(surface uint32) {
	p := c.pend[surface]
	delete(c.pend, surface)
	if sub, ok := c.subOf[surface]; ok && !c.desync[sub] {
		if p != nil {
			if c.cached[surface] == nil {
				c.cached[surface] = &pendingState{}
			}
			c.cached[surface].merge(p)
		}
	} else {
		l := c.layer[surface]
		l.apply(c.cached[surface])
		l.apply(p)
		delete(c.cached, surface)
		c.layer[surface] = l
	}
	for id, sub := range c.subsurfaces {
		if sub.parent != surface {
			continue
		}
		if pos, ok := c.posPending[id]; ok {
			c.position[id] = pos
			delete(c.posPending, id)
		}
		if !c.desync[id] {
			if q := c.cached[sub.surface]; q != nil {
				l := c.layer[sub.surface]
				l.apply(q)
				c.layer[sub.surface] = l
				delete(c.cached, sub.surface)
			}
		}
	}
}

func (c *conn) dropSubsurface(id uint32) {
	if sub, ok := c.subsurfaces[id]; ok && c.subOf[sub.surface] == id {
		delete(c.subOf, sub.surface)
	}
	delete(c.subsurfaces, id)
	delete(c.position, id)
	delete(c.posPending, id)
	delete(c.desync, id)
}

// setGeometry records r as the app window's geometry and returns the
// set_window_geometry to send, or nothing when the compositor already has
// it: window geometry is double-buffered state that persists, and a
// repeated one makes some compositors re-layout or re-configure the window.
// Called with c.mu held.
func (c *conn) setGeometry(xdg uint32, r rect) [][]byte {
	if old, ok := c.sent[xdg]; !ok || old != r {
		// A pending resize waits for the geometry (fire bails while it is
		// unknown), so schedule it even when the wire message is dropped
		// below: the first layer extent can equal the pass-through
		// geometry, e.g. a full-screen layer at 0,0.
		c.sent[xdg] = r
		c.schedule(xdg)
	}
	if a := c.asked[xdg]; a != nil && near(Size{r.w, r.h}, a.want) {
		a.honored = true
	}
	if old, ok := c.onServer[xdg]; ok && old == r {
		return nil
	}
	c.onServer[xdg] = r
	c.remember(xdg, r)
	return [][]byte{message(xdg, 3, r.x, r.y, r.w, r.h)}
}

// remember records a geometry sent for xdg. Called with c.mu held.
func (c *conn) remember(xdg uint32, r rect) {
	now := time.Now()
	keep := c.recent[xdg][:0]
	for _, e := range c.recent[xdg] {
		if now.Sub(e.at) < echoWindow {
			keep = append(keep, e)
		}
	}
	c.recent[xdg] = append(keep, sentSize{Size{r.w, r.h}, now})
}

// isEcho reports whether size matches a geometry sent lately. Called with
// c.mu held.
func (c *conn) isEcho(xdg uint32, size Size) bool {
	for _, e := range c.recent[xdg] {
		if time.Since(e.at) < echoWindow && abs(e.size.W-size.W) <= sizeSlack && abs(e.size.H-size.H) <= sizeSlack {
			return true
		}
	}
	return false
}

// schedule acts on a pending size request once things settle: when the
// compositor stops sending sizes and the window's geometry is known.
// Called with c.mu held.
func (c *conn) schedule(xdg uint32) {
	if c.resize == nil || !c.pending[xdg] {
		return
	}
	if t := c.timers[xdg]; t != nil {
		t.Stop()
	}
	c.timers[xdg] = time.AfterFunc(resizeDelay, func() { c.fire(xdg) })
}

func (c *conn) fire(xdg uint32) {
	c.mu.Lock()
	cur, known := c.sent[xdg]
	want, appID := c.want[xdg], c.appIDOf[xdg]
	if !known || !c.pending[xdg] {
		// Geometry not known yet: the next commit schedules again.
		c.mu.Unlock()
		return
	}
	c.pending[xdg] = false
	if !c.shouldAsk(xdg, Size{cur.w, cur.h}, want) {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.resize(appID, Size{cur.w, cur.h}, want)
}

// shouldAsk decides whether to ask Android to resize the window from cur to
// want, and records the request. Called with c.mu held.
func (c *conn) shouldAsk(xdg uint32, cur, want Size) bool {
	t := now()
	a := c.asked[xdg]
	if a != nil && !near(a.want, want) {
		// The compositor wants something new: earlier refusals don't apply.
		delete(c.asked, xdg)
		a = nil
	}
	if near(cur, want) {
		return false
	}
	if a != nil {
		declined := !a.honored && t.Sub(a.last) < declineBackoff
		looping := a.count >= maxRepeats && t.Sub(a.first) < repeatWindow
		if declined || looping {
			if !a.loggedSkipped {
				a.loggedSkipped = true
				log := slog.Debug
				if debug {
					log = slog.Info
				}
				log("wayland: not asking again for a size the app did not keep",
					"app_id", c.appIDOf[xdg], "w", want.W, "h", want.H, "cur_w", cur.W, "cur_h", cur.H,
					"declined", declined, "requests", a.count)
			}
			return false
		}
		if t.Sub(a.first) >= repeatWindow {
			a.first, a.count = t, 0
		}
		a.count++
		a.last, a.honored, a.loggedSkipped = t, false, false
		return true
	}
	c.asked[xdg] = &ask{want: want, first: t, last: t, count: 1}
	return true
}

func near(a, b Size) bool {
	return abs(a.W-b.W) <= sizeSlack && abs(a.H-b.H) <= sizeSlack
}

func abs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// bounds is the union of the visible layer subsurfaces of a window surface,
// in their committed state.
func (c *conn) bounds(parent uint32) (rect, bool) {
	var r rect
	found := false
	for id, sub := range c.subsurfaces {
		if sub.parent != parent {
			continue
		}
		// Hidden layers (no buffer) and layers without a size don't count.
		l := c.layer[sub.surface]
		d := l.dest
		if !l.buffer || !l.hasDest || d.w <= 1 || d.h <= 1 {
			continue
		}
		p := c.position[id]
		if !found {
			r, found = rect{p.x, p.y, d.w, d.h}, true
			continue
		}
		x0, y0 := min(r.x, p.x), min(r.y, p.y)
		x1, y1 := max(r.x+r.w, p.x+d.w), max(r.y+r.h, p.y+d.h)
		r = rect{x0, y0, x1 - x0, y1 - y0}
	}
	return r, found
}

// Listen creates the proxy socket (removing a stale one).
func Listen(path string) (*net.UnixListener, error) {
	os.Remove(path)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	l.SetUnlinkOnClose(true)
	return l, nil
}
