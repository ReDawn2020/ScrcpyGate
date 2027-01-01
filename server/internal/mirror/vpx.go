package mirror

import (
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/vpx"
	"io"
	"time"
)

// ReadCodecStream leaves every existing H.264 transport on its original parser.
func ReadCodecStream(r io.Reader, mode, codec string, emit func(Frame)) error {
	if codec == "" || codec == "h264" {
		return ReadStream(r, mode, emit)
	}
	if mode != "raw" || codec != "vp8" && codec != "vp9" {
		return invalidStream
	}
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	magic := "VP80"
	if codec == "vp9" {
		magic = "VP90"
	}
	w, h := be.Uint32(header[4:]), be.Uint32(header[8:])
	if string(header[:4]) != magic || w == 0 || h == 0 || w > 8192 || h > 8192 || uint64(w)*uint64(h) > 16<<20 {
		return invalidStream
	}
	var seq uint32
	var active bool
	var previous uint64
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return err
		}
		flags, size := be.Uint64(header[:8]), be.Uint32(header[8:])
		if flags>>62 != 0 || size == 0 || size > maxNAL {
			return invalidStream
		}
		pts := flags & ((1 << 61) - 1)
		if seq > 0 && pts < previous {
			return invalidStream
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(r, data); err != nil {
			return err
		}
		info, err := vpx.Parse(codec, data)
		if err != nil || info.Key != (flags&(1<<61) != 0) || info.Key && (info.Width != int(w) || info.Height != int(h)) {
			return invalidStream
		}
		if !active && !info.Key {
			continue
		}
		seq++
		reset := !active
		active = true
		previous = pts
		emit(Frame{Data: data, Seq: seq, Generation: 1, PTS: pts, Arrival: uint64(time.Since(clockStart).Microseconds()),
			Width: uint16(w), Height: uint16(h), Key: info.Key, Config: info.Key, Reset: reset})
	}
}
