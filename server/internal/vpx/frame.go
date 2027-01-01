// Package vpx validates the uncompressed VP8/VP9 headers used by FrameBus.
package vpx

import (
	"encoding/binary"
	"errors"
)

var ErrFrame = errors.New("invalid VP8/VP9 frame")

type Info struct {
	Key           bool
	Width, Height int
}
type bits struct {
	data   []byte
	offset int
	bad    bool
}

func (b *bits) read(n int) uint32 {
	var v uint32
	for range n {
		if b.offset >= len(b.data)*8 {
			b.bad = true
			return 0
		}
		v = v<<1 | uint32(b.data[b.offset/8]>>uint(7-b.offset%8)&1)
		b.offset++
	}
	return v
}

// Parse supports VP8 and the profile-0, 8-bit VP9 stream emitted by libvpx.
func Parse(codec string, data []byte) (Info, error) {
	var info Info
	switch codec {
	case "vp8":
		if len(data) < 3 {
			return info, ErrFrame
		}
		info.Key = data[0]&1 == 0
		if !info.Key {
			return info, nil
		}
		if len(data) < 10 || string(data[3:6]) != "\x9d\x01\x2a" {
			return info, ErrFrame
		}
		info.Width = int(binary.LittleEndian.Uint16(data[6:])) & 0x3fff
		info.Height = int(binary.LittleEndian.Uint16(data[8:])) & 0x3fff
	case "vp9":
		if len(data) == 0 {
			return info, ErrFrame
		}
		b := bits{data: data}
		if b.read(2) != 2 {
			return info, ErrFrame
		}
		profile := b.read(1) | b.read(1)<<1
		if profile != 0 {
			return info, ErrFrame
		}
		if b.read(1) != 0 {
			return info, ErrFrame
		} // no show-existing/hidden-reference frames
		info.Key = b.read(1) == 0
		b.read(1)
		b.read(1) // show_frame, error_resilient_mode
		if b.bad {
			return info, ErrFrame
		}
		if !info.Key {
			return info, nil
		}
		if b.read(24) != 0x498342 {
			return info, ErrFrame
		}
		if b.read(3) == 7 {
			return info, ErrFrame
		} // RGB is not valid in profile 0
		b.read(1) // color_range; subsampling is fixed at 4:2:0
		info.Width = int(b.read(16)) + 1
		info.Height = int(b.read(16)) + 1
		if b.bad {
			return info, ErrFrame
		}
	default:
		return info, ErrFrame
	}
	if info.Width <= 0 || info.Height <= 0 || info.Width > 8192 || info.Height > 8192 {
		return info, ErrFrame
	}
	return info, nil
}
