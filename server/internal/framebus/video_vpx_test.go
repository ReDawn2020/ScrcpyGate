package framebus

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"
)

func TestVideoRequests(t *testing.T) {
	for _, tc := range []struct{ line, codec string }{
		{"FBV1 1280 30 2000000\n", "h264"},
		{"FBV2 vp8 1280 30 2000000\n", "vp8"},
		{"FBV2 vp9 1280 30 2000000\n", "vp9"},
	} {
		codec, w, fps, rate, err := parseVideoRequest(tc.line)
		if err != nil || codec != tc.codec || w != 1280 || fps != 30 || rate != 2000000 {
			t.Fatalf("%s: %v", tc.line, err)
		}
	}
	for _, line := range []string{"FBV2 av1 1280 30 1\n", "FBV2 vp8 0 30 1\n", "FBV2 vp9 1280 31 1\n", "FBV2 vp8 1280 30 1"} {
		if _, _, _, _, err := parseVideoRequest(line); err == nil {
			t.Fatalf("accepted %q", line)
		}
	}
}

func TestRealIVFConversion(t *testing.T) {
	for _, codec := range []string{"vp8", "vp9"} {
		body, err := os.ReadFile("../vpx/testdata/" + codec + ".ivf")
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err = writeIVFVideo(&out, bytes.NewReader(body), codec, 64, 36, 30, nil); !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		data := out.Bytes()
		magic := "VP80"
		if codec == "vp9" {
			magic = "VP90"
		}
		if string(data[:4]) != magic || binary.BigEndian.Uint32(data[4:]) != 64 {
			t.Fatal("bad header")
		}
		frames, keys := 0, 0
		for data = data[12:]; len(data) > 0; {
			flags, n := binary.BigEndian.Uint64(data), int(binary.BigEndian.Uint32(data[8:]))
			if flags&(1<<61) != 0 {
				keys++
			}
			if flags&((1<<61)-1) != uint64(frames)*1000000/30 {
				t.Fatal("bad PTS")
			}
			frames++
			data = data[12+n:]
		}
		if frames != 12 || keys != 2 {
			t.Fatalf("%s %d/%d", codec, frames, keys)
		}
		bad := bytes.Clone(body)
		binary.LittleEndian.PutUint32(bad[32:], 9<<20)
		if err := writeIVFVideo(io.Discard, bytes.NewReader(bad), codec, 64, 36, 30, nil); err == nil {
			t.Fatal("unbounded frame accepted")
		}
	}
}
