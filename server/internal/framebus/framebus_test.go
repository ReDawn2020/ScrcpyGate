package framebus

import (
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
)

func TestExactMapping(t *testing.T) {
	c := new(config.Config)
	t.Setenv("FRAMEBUS_DEVICES", `{"ad12:5555":"/run/framebus/ad12","bad":"../else","unclean":"/run/../etc"}`)
	for _, address := range []string{"", "ad12", "ad12:5556", "bad", "unclean"} {
		if Directory(c, address) != "" {
			t.Fatal(address)
		}
	}
	if mapping(c, "ad12:5555") != "" {
		t.Fatal("invalid mixed map")
	}
	t.Setenv("FRAMEBUS_DEVICES", `{"ad12:5555":"/run/framebus/ad12"}`)
	if runtime.GOOS != "linux" && (Directory(c, "ad12:5555") != "" || VideoAvailable(c, "ad12:5555")) {
		t.Fatal("local FrameBus requires a Linux host")
	}
	if got := mapping(c, "ad12:5555"); got != "/run/framebus/ad12" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("FRAMEBUS_DEVICES", `{"ad12:5555":"/run/framebus/ad12","x":3}`)
	if mapping(c, "ad12:5555") != "" {
		t.Fatal("invalid map must not select a device")
	}
}

func TestFrameHeader(t *testing.T) {
	var b [56]byte
	copy(b[:], "FB02")
	for i, n := range []uint32{1280, 720, 3, 5120, 9} {
		binary.BigEndian.PutUint32(b[(i+1)*4:], n)
	}
	w, h, f, err := header(b)
	if err != nil || w != 1280 || h != 720 || f != 9 {
		t.Fatal(w, h, f, err)
	}
	for _, bad := range [][2]uint32{{0, 0}, {1, 0}, {1, 0xffffffff}, {2, 0xffffffff}, {3, 4}, {4, 20}, {5, 2}, {5, 14}, {5, 16}} {
		msg := b
		binary.BigEndian.PutUint32(msg[4*bad[0]:], bad[1])
		if _, _, _, err := header(msg); err == nil {
			t.Fatal("accepted invalid header", bad)
		}
	}
}

func TestVideoPolicy(t *testing.T) {
	c := new(config.Config)
	t.Setenv("FRAMEBUS_DEVICES", `{"ad12:5555":"/run/framebus/ad12","mapped":"/run/framebus/other"}`)
	t.Setenv("FRAMEBUS_VIDEO_DEVICES", `["ad12:5555","unmapped"]`)
	on, off := c.Encoder(`{"framebus_video":true}`), c.Encoder(`{"framebus_video":false}`)
	if !videoSelected(c, "ad12:5555") || videoSelected(off, "ad12:5555") || videoSelected(c, "mapped") || !videoSelected(on, "mapped") {
		t.Fatal("video policy default or explicit override ignored")
	}
	if VideoEnabled(on, "unmapped") || VideoEnabled(c, "ad12:5555") != (runtime.GOOS == "linux") {
		t.Fatal("need an exact Linux mapping")
	}
	t.Setenv("FRAMEBUS_VIDEO_DEVICES", `["ad12:5555",2]`)
	if videoSelected(c, "ad12:5555") {
		t.Fatal("malformed allowlist")
	}
}
