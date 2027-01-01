package framebus

import (
	"encoding/binary"
	"fmt"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/vpx"
	"io"
	"strconv"
	"strings"
)

func parseVideoRequest(line string) (codec string, size, fps, rate int, err error) {
	fields := strings.Fields(line)
	codec = "h264"
	if len(fields) == 5 && fields[0] == "FBV2" && (fields[1] == "vp8" || fields[1] == "vp9") {
		codec = fields[1]
		fields = append(fields[:1], fields[2:]...)
	} else if len(fields) != 4 || fields[0] != "FBV1" {
		return "", 0, 0, 0, errProtocol
	}
	size, err = strconv.Atoi(fields[1])
	if err != nil {
		return
	}
	fps, err = strconv.Atoi(fields[2])
	if err != nil {
		return
	}
	rate, err = strconv.Atoi(fields[3])
	if err != nil {
		return
	}
	if !strings.HasSuffix(line, "\n") || size < 16 || size > 1280 || fps < 1 || fps > 30 || rate < 1 || rate > 1_000_000_000 {
		err = errProtocol
	}
	return
}

// writeIVFVideo removes the container and writes bounded VPx access units.
func writeIVFVideo(dst io.Writer, src io.Reader, codec string, w, h, fps int, touch func()) error {
	var file [32]byte
	if _, err := io.ReadFull(src, file[:]); err != nil {
		return err
	}
	magic := "VP80"
	if codec == "vp9" {
		magic = "VP90"
	}
	le, be := binary.LittleEndian, binary.BigEndian
	if codec != "vp8" && codec != "vp9" || string(file[:4]) != "DKIF" || le.Uint16(file[4:]) != 0 || le.Uint16(file[6:]) != 32 ||
		string(file[8:12]) != magic || int(le.Uint16(file[12:])) != w || int(le.Uint16(file[14:])) != h || fps <= 0 {
		return errProtocol
	}
	var header [12]byte
	copy(header[:4], magic)
	be.PutUint32(header[4:], uint32(w))
	be.PutUint32(header[8:], uint32(h))
	if _, err := dst.Write(header[:]); err != nil {
		return err
	}
	var index uint64
	for {
		if _, err := io.ReadFull(src, header[:]); err != nil {
			return err
		}
		n := le.Uint32(header[:])
		if n == 0 || n > 8<<20 {
			return errProtocol
		}
		frame := make([]byte, n)
		if _, err := io.ReadFull(src, frame); err != nil {
			return err
		}
		info, err := vpx.Parse(codec, frame)
		if err != nil || info.Key && (info.Width != w || info.Height != h) || index == 0 && !info.Key {
			return errProtocol
		}
		pts := index * 1_000_000 / uint64(fps)
		if info.Key {
			pts |= 1 << 61
		}
		be.PutUint64(header[:8], pts)
		be.PutUint32(header[8:], n)
		if _, err := dst.Write(header[:]); err != nil {
			return err
		}
		if _, err := dst.Write(frame); err != nil {
			return err
		}
		if touch != nil {
			touch()
		}
		index++
	}
}

func vpxEncoderArgs(codec string, w, h, fps, rate int) ([]string, error) {
	if codec != "vp8" && codec != "vp9" {
		return nil, fmt.Errorf("unsupported experimental codec")
	}
	encoder := "libvpx"
	if codec == "vp9" {
		encoder = "libvpx-vp9"
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-f", "rawvideo", "-pix_fmt", "rgb24",
		"-s", "1280x720", "-r", fmt.Sprint(fps), "-probesize", "32", "-analyzeduration", "0", "-i", "pipe:0", "-an", "-vf", fmt.Sprintf("scale=%d:%d:flags=fast_bilinear,format=yuv420p", w, h),
		"-c:v", encoder, "-deadline", "realtime", "-cpu-used", "8", "-threads", "2", "-lag-in-frames", "0", "-auto-alt-ref", "0",
		"-error-resilient", "1", "-b:v", fmt.Sprint(rate), "-g", fmt.Sprint(max(1, fps/2))}
	if codec == "vp9" {
		args = append(args, "-row-mt", "1")
	}
	return append(args, "-flush_packets", "1", "-f", "ivf", "pipe:1"), nil
}
