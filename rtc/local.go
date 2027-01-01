package main

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"github.com/pion/ice/v4"
	"io"
	"net"
	"time"
)

// runLocalBridge takes bounded complete frames from the authenticated local gateway.
// Android/FrameBus retains ownership of capture and input; there is no transcoding here.
func runLocalBridge(ctx context.Context, cancel context.CancelFunc, mux ice.UDPMux, start message, in <-chan message) error {
	if start.Codec != "h264" && start.Codec != "vp8" && start.Codec != "vp9" {
		return errors.New("unsupported local codec")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	h := &hub{viewers: map[string]*viewer{}, mux: mux, syncNeeded: make(chan struct{}, 1), codec: start.Codec}
	defer func() {
		h.mu.Lock()
		ids := make([]string, 0, len(h.viewers))
		for id := range h.viewers {
			ids = append(ids, id)
		}
		h.mu.Unlock()
		for _, id := range ids {
			h.close(id)
		}
	}()
	go func() { <-ctx.Done(); ln.Close() }()
	go func() {
		defer cancel()
		var conn net.Conn
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			c.SetReadDeadline(time.Now().Add(3 * time.Second))
			line := make([]byte, len(start.Token)+1)
			_, e = io.ReadFull(c, line)
			if e == nil && subtle.ConstantTimeCompare(line, []byte(start.Token+"\n")) == 1 {
				conn = c
				break
			}
			c.Close()
		}
		defer conn.Close()
		conn.SetReadDeadline(time.Time{})
		go func() { <-ctx.Done(); conn.Close() }()
		active := false
		for {
			var header [12]byte
			if _, e := io.ReadFull(conn, header[:]); e != nil {
				return
			}
			flags, n := binary.BigEndian.Uint64(header[:8]), binary.BigEndian.Uint32(header[8:])
			if flags>>62 != 0 || n == 0 || n > maxFrame {
				return
			}
			f := &frame{Data: make([]byte, n), Key: flags&(1<<61) != 0, Timestamp: uint32((flags & ((1 << 61) - 1)) * 9 / 100)}
			if _, e := io.ReadFull(conn, f.Data); e != nil {
				return
			}
			if f.Key {
				active = true
			}
			if active {
				h.publish(f)
			}
		}
	}()
	emit(message{Type: "ready", ID: start.ID, Port: ln.Addr().(*net.TCPAddr).Port})
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.syncNeeded:
			emit(message{Type: "sync", Stream: start.Stream})
		case m, ok := <-in:
			if !ok {
				return nil
			}
			switch m.Type {
			case "offer":
				h.offer(ctx, m)
			case "restart":
				h.restart(ctx, m)
			case "close":
				h.close(m.Peer)
			}
		}
	}
}
