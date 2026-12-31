package framebus

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/scrcpy"
)

func TestWindowsEncoderPolicy(t *testing.T) {
	c := new(config.Config)
	dir, _ := pipeFixture(t, "capture")
	const addr = "127.0.0.1:15555"
	t.Setenv("FRAMEBUS_DEVICES", fmt.Sprintf(`{"127.0.0.1:15555":%q}`, dir))
	t.Setenv("FRAMEBUS_VIDEO_DEVICES", "")
	for _, path := range []string{"", "ffmpeg.exe", `\\server\share\ffmpeg.exe`, `C:\Windows\System32\cmd.exe`, filepath.Join(dir, "missing", "ffmpeg.exe")} {
		t.Setenv("FRAMEBUS_FFMPEG", path)
		if VideoAvailable(c, addr) || VideoEnabled(c.Encoder(`{"framebus_video":true}`), addr) {
			t.Fatal("unsafe or unavailable encoder selected")
		}
	}
	// Policy checks do not run the executable.
	path := filepath.Join(dir, "ffmpeg.exe")
	if err := os.WriteFile(path, []byte("placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FRAMEBUS_FFMPEG", path)
	if VideoEnabled(c, addr) || !VideoReady(dir) || VideoEnabled(c, "other") {
		t.Fatal("mapped Windows video must stay on scrcpy by default")
	}
	t.Setenv("FRAMEBUS_VIDEO_DEVICES", `["127.0.0.1:15555"]`)
	if !VideoEnabled(c, addr) || VideoEnabled(c.Encoder(`{"framebus_video":false}`), addr) {
		t.Fatal("explicit allowlist or scrcpy override ignored")
	}
	t.Setenv("FRAMEBUS_VIDEO_DEVICES", "[]")
	if VideoEnabled(c, addr) || !VideoEnabled(c.Encoder(`{"framebus_video":true}`), addr) {
		t.Fatal("explicit video selection ignored")
	}
}

// TestWindowsEncodedVideo uses real local pipes, a protected section and the
// operator-selected FFmpeg. It never connects to a device or injects input.
func TestWindowsEncodedVideo(t *testing.T) {
	if os.Getenv("FRAMEBUS_FFMPEG") == "" {
		t.Skip("set FRAMEBUS_FFMPEG to a trusted local ffmpeg.exe with libx264")
	}
	dir, server := pipeFixture(t, "capture")
	slot := slotFixture(t, false)
	conn, err := Dial(filepath.Join(dir, "video.sock"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = server.Write(append([]byte{1}, slot...)); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan int, 1)
	go func() {
		var b [56]byte
		copy(b[:], "FB02")
		for i, n := range []uint32{1280, 720, 3, 5120} {
			binary.BigEndian.PutUint32(b[(i+1)*4:], n)
		}
		var op [1]byte
		for count := 0; ; count++ {
			if _, err := io.ReadFull(server, op[:]); err != nil || op[0] == 0 {
				stopped <- count
				return
			}
			binary.BigEndian.PutUint64(b[24:], uint64(count+1))
			if op[0] != 4 {
				stopped <- -1
				return
			}
			if _, err := server.Write(b[:]); err != nil {
				stopped <- count
				return
			}
			if _, err := io.ReadFull(server, op[:]); err != nil || op[0] != 5 {
				stopped <- -1
				return
			}
		}
	}()
	if _, err = io.WriteString(conn, "FBV1 640 12 1200000\n"); err != nil {
		t.Fatal(err)
	}
	reader, err := scrcpy.Open(conn, false)
	if err != nil {
		t.Fatal(err)
	}
	keys := 0
	var pts uint64
	for i := 0; i < 12; i++ {
		p, err := reader.ReadPacket()
		if err != nil || reader.Width != 640 || reader.Height != 360 || i > 0 && p.PTS <= pts {
			t.Fatal("bad video packet", i, err, reader.Width, reader.Height, p.PTS)
		}
		pts = p.PTS
		if bytes.Contains(p.Data, []byte{0, 0, 1, 0x65}) {
			if !bytes.Contains(p.Data, []byte{0, 0, 1, 0x67}) || !bytes.Contains(p.Data, []byte{0, 0, 1, 0x68}) {
				t.Fatal("IDR lacks SPS/PPS")
			}
			keys++
		}
		if i == 0 {
			if keys != 1 {
				t.Fatal("first picture not independently decodable")
			}
			if _, err := conn.Write([]byte{'K'}); err != nil {
				t.Fatal(err)
			}
		}
		if keys == 2 {
			break
		}
	}
	if keys != 2 {
		t.Fatal("missing recovery IDR")
	}
	start := time.Now()
	conn.Close()
	if time.Since(start) > 2*time.Second {
		t.Fatal("encoder shutdown stalled")
	}
	select {
	case n := <-stopped:
		if n < 2 {
			t.Fatal("missing FB02 acknowledgements", n)
		}
	case <-time.After(time.Second):
		t.Fatal("capture still open after stop")
	}
}
