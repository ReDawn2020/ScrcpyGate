package framebus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// Only a deployment setting can name an encoder. Never search PATH, the
// working directory, the bus directory or a browser-supplied configuration.
func encoderPath() string {
	name := os.Getenv("FRAMEBUS_FFMPEG")
	if !strings.EqualFold(filepath.Base(name), "ffmpeg.exe") || !localFile(name) {
		return ""
	}
	return name
}

func encoderAvailable() bool { return encoderPath() != "" }

func VideoReady(dir string) bool {
	_, err := marker(dir)
	return err == nil && encoderAvailable()
}

type videoPipe struct {
	net.Conn
	stop func()
	done chan struct{}
}

func (p *videoPipe) Close() error {
	p.stop()
	err := p.Conn.Close()
	<-p.done // Wait for the encoder, capture handle and mapped view.
	return err
}

// Serve the same private FBV1 protocol as Linux, entirely in-process. Gate's
// existing source lifecycle owns this one encoder per shared capture.
func dialVideo(dir string, timeout time.Duration) (net.Conn, error) {
	exe := encoderPath()
	if exe == "" {
		return nil, errProtocol
	}
	capture, err := Dial(filepath.Join(dir, "capture.sock"), timeout)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	client, peer := net.Pipe()
	stop := sync.OnceFunc(func() {
		cancel()
		peer.Close()
		capture.Close()
	})
	p := &videoPipe{client, stop, make(chan struct{})}
	go func() {
		defer close(p.done)
		defer stop()
		watchdog := time.AfterFunc(5*time.Second, stop)
		defer watchdog.Stop()
		line, err := bufio.NewReader(io.LimitReader(peer, 64)).ReadString('\n')
		if err != nil {
			return
		}
		codec, size, fps, rate, err := parseVideoRequest(line)
		if err != nil {
			return
		}
		if capture.SetDeadline(time.Now().Add(3*time.Second)) != nil {
			return
		}
		view, err := readOnlySlot(capture)
		if err != nil {
			return
		}
		defer windows.UnmapViewOfFile(view)
		w, h := size&^1, (size*9/16)&^1
		cmd := exec.CommandContext(ctx, exe,
			"-hide_banner", "-loglevel", "error", "-nostdin", "-f", "rawvideo",
			"-pixel_format", "rgb24", "-video_size", "1280x720", "-framerate", strconv.Itoa(fps), "-i", "pipe:0",
			"-an", "-vf", fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", w, h), "-pix_fmt", "yuv420p",
			"-c:v", "libx264", "-threads", "2", "-preset", "ultrafast", "-tune", "zerolatency", "-bf", "0",
			"-b:v", strconv.Itoa(rate), "-maxrate", strconv.Itoa(rate), "-bufsize", strconv.Itoa(rate),
			"-g", strconv.Itoa(max(1, fps/2)), "-x264-params", "aud=1:repeat-headers=1:scenecut=0",
			"-flush_packets", "1", "-f", "h264", "pipe:1")
		if codec != "h264" {
			args, e := vpxEncoderArgs(codec, w, h, fps, rate)
			if e != nil {
				return
			}
			cmd = exec.CommandContext(ctx, exe, args...)
		}
		cmd.Dir = filepath.Dir(exe)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot")}
		in, err := cmd.StdinPipe()
		if err != nil {
			return
		}
		defer in.Close()
		out, err := cmd.StdoutPipe()
		if err != nil {
			return
		}
		defer out.Close()
		if cmd.Start() != nil {
			return
		}
		var workers sync.WaitGroup
		workers.Go(func() {
			defer stop()
			// The CLI has no force-IDR control channel. A short, fixed GOP
			// services all queued recovery requests within the next half-second.
			var op [1]byte
			for {
				if _, err := io.ReadFull(peer, op[:]); err != nil || op[0] != 'K' {
					return
				}
			}
		})
		workers.Go(func() {
			defer stop()
			tick := time.NewTicker(time.Second / time.Duration(fps))
			defer tick.Stop()
			rgb := make([]byte, 1280*720*3)
			for {
				if capture.SetDeadline(time.Now().Add(3*time.Second)) != nil || readRGB(capture, view, rgb) != nil {
					return
				}
				if _, err := in.Write(rgb); err != nil {
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		})
		if codec == "h264" {
			writeVideo(peer, out, w, h, fps, watchdog)
		} else {
			_ = writeIVFVideo(peer, out, codec, w, h, fps, func() { watchdog.Reset(5 * time.Second) })
		}
		stop()
		workers.Wait()
		cmd.Wait()
	}()
	return p, nil
}

// x264 starts every access unit with a four-byte Annex-B start code and AUD.
// Read one complete picture at a time, retaining its SPS/PPS for Gate's parser.
func writeVideo(dst io.Writer, src io.Reader, w, h, fps int, watchdog *time.Timer) {
	aud := []byte{0, 0, 0, 1, 9}
	scan := bufio.NewScanner(src)
	scan.Buffer(make([]byte, 64<<10), 8<<20)
	searched := len(aud)
	scan.Split(func(data []byte, eof bool) (int, []byte, error) {
		if len(data) >= len(aud) && !bytes.HasPrefix(data, aud) {
			return 0, nil, errProtocol
		}
		if len(data) > searched {
			if i := bytes.Index(data[searched:], aud); i >= 0 {
				n := searched + i
				searched = len(aud)
				return n, data[:n], nil
			}
			searched = max(len(aud), len(data)-len(aud)+1)
		}
		if eof {
			return 0, nil, io.EOF
		}
		return 0, nil, nil
	})
	var b [12]byte
	var index uint64
	for scan.Scan() {
		if index == 0 {
			b[0] = 128
			binary.BigEndian.PutUint32(b[4:], uint32(w))
			binary.BigEndian.PutUint32(b[8:], uint32(h))
			if _, err := dst.Write(b[:]); err != nil {
				return
			}
		}
		binary.BigEndian.PutUint64(b[:], index*1_000_000/uint64(fps))
		binary.BigEndian.PutUint32(b[8:], uint32(len(scan.Bytes())))
		if _, err := dst.Write(b[:]); err != nil {
			return
		}
		if _, err := dst.Write(scan.Bytes()); err != nil {
			return
		}
		watchdog.Reset(5 * time.Second)
		index++
	}
}
