// Package api defines the messages exchanged between the unprivileged
// lapis client and the root control service.
package api

import "regexp"

// Session describes the desktop session the container is attached to.
type Session struct {
	UserName         string `json:"user_name"`
	UID              int    `json:"uid"`
	GID              int    `json:"gid"`
	PID              int    `json:"pid"`
	XDGDataHome      string `json:"xdg_data_home"`
	XDGRuntimeDir    string `json:"xdg_runtime_dir"`
	WaylandDisplay   string `json:"wayland_display"`
	PulseRuntimePath string `json:"pulse_runtime_path"`
	DataDir          string `json:"data_dir"`
	LCDDensity       string `json:"lcd_density"`
	BackgroundStart  bool   `json:"background_start"`
}

// Container states reported by the status operation.
const (
	StateStopped = "STOPPED"
	StateRunning = "RUNNING"
	StateFrozen  = "FROZEN"
)

// Operations understood by the control service.
const (
	OpStart    = "start"
	OpStop     = "stop"
	OpFreeze   = "freeze"
	OpUnfreeze = "unfreeze"
	OpStatus   = "status"
	OpGetprop  = "getprop"
	OpApps     = "apps"
	OpLaunch   = "launch"
	OpFullUI   = "full-ui"
	OpRestart  = "restart"
	OpAdbKey   = "adb-key"
	OpMaximize = "maximize"
	OpResize   = "resize"
	OpKeyboard = "keyboard"
	// Install, uninstall and list the user's apps (app stores).
	OpInstall   = "install"
	OpUninstall = "uninstall"
	OpPackages  = "packages"
	// Hand the host's game controllers to Android.
	OpGamepads = "gamepads"
)

type Request struct {
	Op      string   `json:"op"`
	Session *Session `json:"session,omitempty"`
	Package string   `json:"package,omitempty"`
	Prop    string   `json:"prop,omitempty"`
	Key     string   `json:"key,omitempty"`
	// Install sends no path: the APK travels as a file descriptor
	// (SCM_RIGHTS) with the request, opened by the client.
	// Resize: the size the app's host window should have.
	ToWidth  int `json:"to_width,omitempty"`
	ToHeight int `json:"to_height,omitempty"`
}

type App struct {
	Package  string `json:"package"`
	Activity string `json:"activity"`
}

// Package is an app the user installed, with its version.
type Package struct {
	Package     string `json:"package"`
	VersionCode int64  `json:"version_code"`
}

type Response struct {
	OK       bool      `json:"ok"`
	Error    string    `json:"error,omitempty"`
	State    string    `json:"state,omitempty"`
	Session  *Session  `json:"session,omitempty"`
	Value    string    `json:"value,omitempty"`
	Apps     []App     `json:"apps,omitempty"`
	Packages []Package `json:"packages,omitempty"`
}

var pkgName = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)+$`)

// ValidPackage reports whether s is a well-formed Android package name.
func ValidPackage(s string) bool { return pkgName.MatchString(s) }
