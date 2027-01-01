package rdctun

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

const DefaultGatePort = 15788

// GatePort is the dedicated RDS data port, independent of the web listener.
func GatePort() (uint16, error) {
	raw := os.Getenv("SG_RDS_GATE_PORT")
	if raw == "" {
		return DefaultGatePort, nil
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil || port == 0 {
		return 0, errors.New("SG_RDS_GATE_PORT 必须是 1–65535 的十进制端口号")
	}
	return uint16(port), nil
}

// This directory is public metadata on the host, never the container's
// private socket mount. Only the listener owner can replace an announcement.
func publishPort(dir string, addr netip.AddrPort) (func(), error) {
	if err := os.Mkdir(dir, 0755); err == nil {
		// A restrictive service umask must not prevent rdc from reading it.
		if err := os.Chmod(dir, 0755); err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm() != 0755 {
		return nil, errors.New("Gate 端口公告目录必须为独立目录，权限为 0755")
	}
	path := filepath.Join(dir, addr.Addr().String()+".port")
	f, err := os.CreateTemp(dir, ".port-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(strconv.Itoa(int(addr.Port())) + "\n")
	if err == nil {
		err = f.Chmod(0644)
	}
	original, statErr := f.Stat()
	if err = errors.Join(err, statErr, f.Close()); err != nil {
		return nil, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return nil, err
	}
	return sync.OnceFunc(func() {
		// A delayed Close must not withdraw a replacement listener's port.
		if current, err := os.Lstat(path); err == nil && os.SameFile(current, original) {
			os.Remove(path)
		}
	}), nil
}
