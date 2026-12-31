package framebus

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
	"golang.org/x/sys/windows"
)

func TestWindowsMapping(t *testing.T) {
	t.Setenv("FRAMEBUS_FFMPEG", "")
	c := new(config.Config)
	dir := t.TempDir()
	t.Setenv("FRAMEBUS_DEVICES", fmt.Sprintf(`{"box:5555":%q}`, dir))
	t.Setenv("FRAMEBUS_VIDEO_DEVICES", `["box:5555"]`)
	if Directory(c, "box:5555") != dir || Directory(c, "box") != "" || VideoEnabled(c, "box:5555") {
		t.Fatal("expected exact local mapping with scrcpy video")
	}
	for _, invalid := range []string{`C:\`, `C:relative`, `C:\foo\..\bar`, `C:\foo.`, `C:\aux`, `C:\dir:stream`,
		`\\server\share\bus`, `\\?\C:\dir`, `\\.\pipe\bus`, "/run/framebus", strings.ToUpper(dir)} {
		t.Setenv("FRAMEBUS_DEVICES", fmt.Sprintf(`{"box:5555":%q,"other":%q}`, dir, invalid))
		if Directory(c, "box:5555") != "" {
			t.Fatal("accepted unsafe or duplicate mapping", invalid)
		}
	}
}

func randomToken() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func TestWindowsMarker(t *testing.T) {
	dir, id := t.TempDir(), randomToken()
	for _, value := range []string{id + "\r", id + "\n\n", id + "x", id[:31], strings.Repeat("A", 32), `\\host\pipe\input`, id + strings.Repeat(" ", 4096)} {
		if err := os.WriteFile(filepath.Join(dir, "framebus.win"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := marker(dir); err == nil {
			t.Fatal("accepted malformed marker")
		}
	}
}

// A disposable local byte pipe, with a real kernel session and no Android process.
func pipeFixture(t *testing.T, channel string) (string, *os.File) {
	t.Helper()
	dir, id := t.TempDir(), randomToken()
	if err := os.WriteFile(filepath.Join(dir, "framebus.win"), []byte(id+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	name, _ := windows.UTF16PtrFromString(`\\.\pipe\tinydroid-` + id + "-" + channel)
	h, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 4096, 4096, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(h), "fixture")
	t.Cleanup(func() { f.Close() })
	if err := f.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return dir, f
}

func TestWindowsInputDeadline(t *testing.T) {
	dir, server := pipeFixture(t, "input")
	client, err := Dial(filepath.Join(dir, "input.sock"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if other, err := Dial(filepath.Join(dir, "input.sock"), 25*time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
		if other != nil {
			other.Close()
		}
		t.Fatal("busy pipe did not time out", err)
	}
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Write([]byte("INP1")); err != nil {
		t.Fatal(err)
	}
	var hello [4]byte
	if _, err := io.ReadFull(client, hello[:]); err != nil || string(hello[:]) != "INP1" {
		t.Fatal(hello, err)
	}
	if _, err := client.Write([]byte{10, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	var request [8]byte
	if _, err := io.ReadFull(server, request[:]); err != nil || request != [8]byte{10} {
		t.Fatal(request, err)
	}
	if err := client.SetDeadline(time.Now().Add(30 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Read(hello[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("stalled pipe did not time out", err)
	}
}

func slotFixture(t *testing.T, writable bool) string {
	t.Helper()
	name := randomToken()
	ptr, _ := windows.UTF16PtrFromString(`Local\tinydroid-` + name)
	var sa *windows.SecurityAttributes
	if !writable {
		sd, err := windows.SecurityDescriptorFromString("D:P(A;;RC;;;OW)(A;;0x4;;;WD)")
		if err != nil {
			t.Fatal(err)
		}
		sa = &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	}
	const size = 1280 * 720 * 4
	h, err := windows.CreateFileMapping(windows.InvalidHandle, sa, windows.PAGE_READWRITE, 0, size, ptr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(h) })
	view, err := windows.MapViewOfFile(h, windows.FILE_MAP_WRITE, 0, 0, size)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.UnmapViewOfFile(view) })
	if err := windows.WriteProcessMemory(windows.CurrentProcess(), view, &[]byte{231, 19, 3}[0], 3, nil); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestWindowsCapture(t *testing.T) {
	for _, writable := range []bool{false, true} {
		dir, server := pipeFixture(t, "capture")
		name := slotFixture(t, writable)
		done := make(chan error, 1)
		go func() {
			var b [56]byte
			copy(b[:], "FB02")
			for i, n := range []uint32{1280, 720, 3, 5120} {
				binary.BigEndian.PutUint32(b[(i+1)*4:], n)
			}
			deadline := time.Now().Add(2 * time.Second)
			for {
				_, e := server.Write(append([]byte{1}, name...))
				if errors.Is(e, windows.ERROR_PIPE_LISTENING) && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
					continue
				}
				if e != nil || writable {
					done <- e
					return
				}
				break
			}
			var wire [3]byte
			if _, err := io.ReadFull(server, wire[:1]); err != nil || wire[0] != 4 {
				done <- errProtocol
				return
			}
			server.Write(b[:])
			if _, err := io.ReadFull(server, wire[1:]); err != nil || wire != [3]byte{4, 5, 0} {
				done <- errProtocol
				return
			}
			done <- nil
		}()
		img, err := Capture(dir)
		if writable {
			if err == nil {
				t.Fatal("accepted writable frame")
			}
		} else if err != nil || img.Rect.Dx() != 1280 || img.Rect.Dy() != 720 || img.Pix[0] != 231 || img.Pix[1] != 19 || img.Pix[2] != 3 || img.Pix[3] != 255 {
			t.Fatal("expected opaque RGB888 frame", err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
