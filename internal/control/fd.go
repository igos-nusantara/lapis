package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"

	"github.com/igos-nusantara/lapis/internal/api"
)

// A request is one JSON line. A file that goes with it (the APK to
// install) travels as SCM_RIGHTS on the same connection: the client opens
// it with its own permissions and mount namespace, so the root service,
// which runs with a private /tmp, never opens a path the user named.

// maxRequest bounds the request line; the largest field is an adb key.
const maxRequest = 1 << 20

// writeRequest sends req as one JSON line, with f's descriptor attached
// when f is not nil.
func writeRequest(c *net.UnixConn, req api.Request, f *os.File) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	var oob []byte
	if f != nil {
		oob = unix.UnixRights(int(f.Fd()))
	}
	n, oobn, err := c.WriteMsgUnix(data, oob, nil)
	if err != nil {
		return err
	}
	if oobn != len(oob) {
		return errors.New("control: file descriptor not sent")
	}
	// The descriptor went with the first byte; a short write only leaves
	// plain data to send.
	if n < len(data) {
		_, err = c.Write(data[n:])
	}
	return err
}

// readRequest reads one JSON request line and at most one file descriptor
// sent with it. The caller owns the returned file.
func readRequest(c *net.UnixConn) (api.Request, *os.File, error) {
	var req api.Request
	var line []byte
	var fds []int
	closeAll := func() {
		for _, fd := range fds {
			unix.Close(fd)
		}
	}
	buf := make([]byte, 64<<10)
	oob := make([]byte, unix.CmsgSpace(4*4))
	for {
		n, oobn, flags, _, err := c.ReadMsgUnix(buf, oob)
		if oobn > 0 {
			got, perr := parseRights(oob[:oobn])
			fds = append(fds, got...)
			if perr != nil {
				closeAll()
				return req, nil, perr
			}
		}
		if flags&unix.MSG_CTRUNC != 0 {
			closeAll()
			return req, nil, errors.New("control: too many file descriptors")
		}
		line = append(line, buf[:n]...)
		if i := bytes.IndexByte(line, '\n'); i >= 0 {
			line = line[:i]
			break
		}
		if err != nil || n == 0 {
			closeAll()
			if err == nil {
				err = errors.New("control: connection closed before the request ended")
			}
			return req, nil, err
		}
		if len(line) > maxRequest {
			closeAll()
			return req, nil, errors.New("control: request too large")
		}
	}
	if len(fds) > 1 {
		closeAll()
		return req, nil, errors.New("control: more than one file descriptor sent")
	}
	if err := json.Unmarshal(line, &req); err != nil {
		closeAll()
		return req, nil, err
	}
	var f *os.File
	if len(fds) == 1 {
		f = os.NewFile(uintptr(fds[0]), "client-file")
	}
	return req, f, nil
}

func parseRights(oob []byte) ([]int, error) {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, err
	}
	var fds []int
	for _, m := range msgs {
		if m.Header.Level != unix.SOL_SOCKET || m.Header.Type != unix.SCM_RIGHTS {
			continue
		}
		got, err := unix.ParseUnixRights(&m)
		if err != nil {
			return fds, err
		}
		fds = append(fds, got...)
	}
	return fds, nil
}

// checkAPK accepts a descriptor the client sent as the APK: a regular file
// opened for reading. It returns the file's size.
func checkAPK(f *os.File) (int64, error) {
	if f == nil {
		return 0, errors.New("no APK file was sent with the request (a lapis client older than the control service?)")
	}
	fl, err := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0)
	if err != nil {
		return 0, err
	}
	if fl&unix.O_PATH != 0 || fl&unix.O_ACCMODE == unix.O_WRONLY {
		return 0, errors.New("the APK file was not opened for reading")
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return 0, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return 0, fmt.Errorf("the APK is not a regular file")
	}
	return st.Size, nil
}
