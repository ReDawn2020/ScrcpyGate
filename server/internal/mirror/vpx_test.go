package mirror

import (
	"bytes"
	"encoding/binary"
	"errors"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/vpx"
	"io"
	"os"
	"testing"
)

func TestReadVPxAndRecovery(t *testing.T) {
	for _, codec := range []string{"vp8", "vp9"} {
		body, err := os.ReadFile("../vpx/testdata/" + codec + ".ivf")
		if err != nil {
			t.Fatal(err)
		}
		var stream bytes.Buffer
		magic := "VP80"
		if codec == "vp9" {
			magic = "VP90"
		}
		stream.WriteString(magic)
		binary.Write(&stream, binary.BigEndian, uint32(64))
		binary.Write(&stream, binary.BigEndian, uint32(36))
		var headers [][12]byte
		var units [][]byte
		for body = body[32:]; len(body) > 0; {
			n := int(binary.LittleEndian.Uint32(body))
			data := body[12 : 12+n]
			info, err := vpx.Parse(codec, data)
			if err != nil {
				t.Fatal(err)
			}
			var header [12]byte
			flags := uint64(len(units) * 33333)
			if info.Key {
				flags |= 1 << 61
			}
			binary.BigEndian.PutUint64(header[:], flags)
			binary.BigEndian.PutUint32(header[8:], uint32(n))
			headers = append(headers, header)
			units = append(units, data)
			body = body[12+n:]
		}
		// An initial delta must never reach a decoder before its fresh keyframe.
		stream.Write(headers[1][:])
		stream.Write(units[1])
		for i := range units {
			stream.Write(headers[i][:])
			stream.Write(units[i])
		}
		var frames []Frame
		err = ReadCodecStream(bytes.NewReader(stream.Bytes()), "raw", codec, func(f Frame) { frames = append(frames, f) })
		if !errors.Is(err, io.EOF) || len(frames) != 12 || !frames[0].Reset || !frames[0].Config || frames[1].Key {
			t.Fatalf("%s: %v frames=%d", codec, err, len(frames))
		}
		corrupted := bytes.Clone(stream.Bytes())
		corrupted[12] ^= 0x20
		if err = ReadCodecStream(bytes.NewReader(corrupted), "raw", codec, func(Frame) {}); err == nil || errors.Is(err, io.EOF) {
			t.Fatal("forged key flag accepted")
		}
		if err = ReadCodecStream(bytes.NewReader(stream.Bytes()), "legacy", codec, func(Frame) {}); err == nil {
			t.Fatal("invalid mode accepted")
		}
	}
}
