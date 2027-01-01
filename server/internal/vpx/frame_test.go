package vpx

import (
	"encoding/binary"
	"os"
	"testing"
)

func TestRealVPxFrames(t *testing.T) {
	for _, codec := range []string{"vp8", "vp9"} {
		t.Run(codec, func(t *testing.T) {
			body, err := os.ReadFile("testdata/" + codec + ".ivf")
			if err != nil {
				t.Fatal(err)
			}
			body = body[32:]
			frames, keys := 0, 0
			for len(body) > 0 {
				n := int(binary.LittleEndian.Uint32(body))
				info, err := Parse(codec, body[12:12+n])
				if err != nil {
					t.Fatalf("frame %d: %v", frames, err)
				}
				if info.Key {
					keys++
					if info.Width != 64 || info.Height != 36 {
						t.Fatal(info)
					}
				}
				frames++
				body = body[12+n:]
			}
			if frames != 12 || keys != 2 {
				t.Fatalf("frames=%d keys=%d", frames, keys)
			}
		})
	}
}

func TestRejectMalformed(t *testing.T) {
	for _, item := range []struct {
		codec string
		data  []byte
	}{
		{"h265", []byte{0x82}}, {"vp8", nil}, {"vp8", []byte{0, 0, 0}},
		{"vp9", nil}, {"vp9", []byte{0}}, {"vp9", []byte{0x88}}, {"vp9", []byte{0x82, 0, 0, 0}},
	} {
		if _, err := Parse(item.codec, item.data); err == nil {
			t.Fatalf("accepted %s %x", item.codec, item.data)
		}
	}
}
