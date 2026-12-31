package framebus

import (
	"image"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var busToken = regexp.MustCompile(`^[0-9a-f]{32}$`)
var openFileMapping = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileMappingW")

func localFile(name string) bool {
	if directoryKey(name) == "" {
		return false
	}
	root, _ := windows.UTF16PtrFromString(name[:3])
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_RAMDISK, windows.DRIVE_REMOVABLE:
	default:
		return false
	}
	// Check each parent before traversing it.
	current := name[:3]
	for part := range strings.SplitSeq(name[3:], `\`) {
		current = filepath.Join(current, part)
		ptr, _ := windows.UTF16PtrFromString(current)
		attrs, err := windows.GetFileAttributes(ptr)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
	}
	fi, err := os.Lstat(name)
	return err == nil && fi.Mode().IsRegular()
}

// The marker supplies only a token, never a pipe name or a path.
func marker(dir string) (string, error) {
	name := filepath.Join(dir, "framebus.win")
	if directoryKey(dir) == "" || !localFile(name) {
		return "", errProtocol
	}
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 35))
	id, crlf := strings.CutSuffix(string(b), "\r\n")
	if !crlf {
		id = strings.TrimSuffix(id, "\n")
	}
	if err != nil || !busToken.MatchString(id) {
		return "", errProtocol
	}
	return id, nil
}

func logonSID(token windows.Token) *windows.SID {
	groups, err := token.GetTokenGroups()
	if err == nil {
		for _, g := range groups.AllGroups() {
			if g.Attributes&windows.SE_GROUP_LOGON_ID == windows.SE_GROUP_LOGON_ID {
				return g.Sid
			}
		}
	}
	return nil
}

func sameLogon(pipe windows.Handle) bool {
	var pid uint32
	if windows.GetNamedPipeServerProcessId(pipe, &pid) != nil {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	var peer windows.Token
	if windows.OpenProcessToken(process, windows.TOKEN_QUERY, &peer) != nil {
		return false
	}
	defer peer.Close()
	a, b := logonSID(windows.GetCurrentProcessToken()), logonSID(peer)
	return a != nil && b != nil && a.Equals(b)
}

type localPipe struct{ *os.File }
type pipeAddr string

func (pipeAddr) Network() string        { return "pipe" }
func (a pipeAddr) String() string       { return string(a) }
func (*localPipe) LocalAddr() net.Addr  { return pipeAddr("Gate") }
func (*localPipe) RemoteAddr() net.Addr { return pipeAddr("TinyDroid") }

// Dial retries only busy opens. The shared INP1 client owns the handshake,
// deadlines and all subsequent requests, including ambiguous writes.
func Dial(name string, timeout time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	channel := filepath.Base(name)
	if channel == "video.sock" {
		return dialVideo(filepath.Dir(name), timeout)
	}
	if channel != "input.sock" && channel != "capture.sock" {
		return nil, errProtocol
	}
	id, err := marker(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	ptr, _ := windows.UTF16PtrFromString(`\\.\pipe\tinydroid-` + id + "-" + strings.TrimSuffix(channel, ".sock"))
	// OVERLAPPED lets Go cancel pending reads/writes on deadline. Identification
	// prevents the server from impersonating the Gate process.
	const flags = windows.FILE_FLAG_OVERLAPPED | windows.SECURITY_SQOS_PRESENT | windows.SECURITY_IDENTIFICATION
	for time.Now().Before(deadline) {
		h, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, flags, 0)
		if err == windows.ERROR_PIPE_BUSY {
			time.Sleep(min(10*time.Millisecond, time.Until(deadline)))
			continue
		}
		if err != nil {
			return nil, err
		}
		if !sameLogon(h) {
			windows.CloseHandle(h)
			return nil, os.ErrPermission
		}
		return &localPipe{os.NewFile(uintptr(h), "FrameBus")}, nil
	}
	return nil, os.ErrDeadlineExceeded
}

func readOnlySlot(c net.Conn) (uintptr, error) {
	var msg [33]byte
	if _, err := io.ReadFull(c, msg[:]); err != nil || msg[0] != 1 || !busToken.Match(msg[1:]) {
		return 0, errProtocol
	}
	name, _ := windows.UTF16PtrFromString(`Local\tinydroid-` + string(msg[1:]))
	open := func(access uintptr) (windows.Handle, error) {
		h, _, err := openFileMapping.Call(access, 0, uintptr(unsafe.Pointer(name)))
		return windows.Handle(h), err
	}
	// A valid section denies the client write access even if it owns the object.
	if h, err := open(windows.FILE_MAP_WRITE); h != 0 {
		windows.CloseHandle(h)
		return 0, errProtocol
	} else if err != windows.ERROR_ACCESS_DENIED {
		return 0, err
	}
	h, err := open(windows.FILE_MAP_READ)
	if h == 0 {
		return 0, err
	}
	defer windows.CloseHandle(h)
	return windows.MapViewOfFile(h, windows.FILE_MAP_READ, 0, 0, 1280*720*4)
}

// Capture copies the fixed RGB888 slot before acknowledging it to the host.
func Capture(dir string) (*image.RGBA, error) {
	c, err := Dial(filepath.Join(dir, "capture.sock"), 300*time.Millisecond)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return nil, err
	}
	view, err := readOnlySlot(c)
	if err != nil {
		return nil, err
	}
	defer windows.UnmapViewOfFile(view)
	rgb := make([]byte, 1280*720*3)
	if err := readRGB(c, view, rgb); err != nil {
		return nil, err
	}
	if _, err := c.Write([]byte{0}); err != nil {
		return nil, err
	}
	return rgba(rgb, 1280, 720), nil
}

// The slot can be reused only after the complete RGB copy and acknowledgement.
func readRGB(c net.Conn, view uintptr, rgb []byte) error {
	if _, err := c.Write([]byte{4}); err != nil {
		return err
	}
	var b [56]byte
	if _, err := io.ReadFull(c, b[:]); err != nil {
		return err
	}
	w, h, flags, err := header(b)
	if err != nil || w != 1280 || h != 720 || flags != 0 || len(rgb) != w*h*3 {
		return errProtocol
	}
	var n uintptr
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), view, &rgb[0], uintptr(len(rgb)), &n); err != nil || int(n) != len(rgb) {
		return errProtocol
	}
	_, err = c.Write([]byte{5})
	return err
}
