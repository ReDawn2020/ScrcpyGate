package rtc

import (
	"context"
	"encoding/binary"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

type localFrame struct {
	data []byte
	pts  uint64
	key  bool
}
type localFrames struct {
	mu      sync.Mutex
	queue   chan localFrame
	bytes   int
	waiting bool
	closed  chan struct{}
	done    chan struct{}
	conn    net.Conn
}

func (p *localFrames) push(frame localFrame) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.closed:
		return false
	case <-p.done:
		return false
	default:
	}
	if len(frame.data) == 0 || len(frame.data) > 8<<20 {
		return false
	}
	if len(p.queue) >= cap(p.queue) || p.bytes+len(frame.data) > 8<<20 {
		for {
			select {
			case f := <-p.queue:
				p.bytes -= len(f.data)
			default:
				goto drained
			}
		}
	drained:
		p.waiting = true
	}
	if p.waiting && !frame.key {
		return false
	}
	if frame.key {
		p.waiting = false
	}
	p.bytes += len(frame.data)
	p.queue <- frame
	return true
}
func (p *localFrames) run() {
	defer close(p.done)
	for {
		select {
		case <-p.closed:
			return
		case f := <-p.queue:
			p.mu.Lock()
			p.bytes -= len(f.data)
			p.mu.Unlock()
			var header [12]byte
			flags := f.pts & ((1 << 61) - 1)
			if f.key {
				flags |= 1 << 61
			}
			binary.BigEndian.PutUint64(header[:8], flags)
			binary.BigEndian.PutUint32(header[8:], uint32(len(f.data)))
			if p.conn.SetWriteDeadline(time.Now().Add(time.Second)) != nil {
				return
			}
			buffers := net.Buffers{header[:], f.data}
			if _, err := buffers.WriteTo(p.conn); err != nil {
				return
			}
		}
	}
}

func LocalInstalled(c *config.Config, root string) bool {
	f, e := os.Stat(bridgePath(c, root))
	return e == nil && f.Mode().IsRegular()
}

// PrepareLocal shares the existing authenticated viewer helper, without an Android agent.
func (h *Hub) PrepareLocal(ctx context.Context, c *config.Config, root, codec string) (*Stream, error) {
	if codec != "h264" && codec != "vp8" && codec != "vp9" {
		return nil, unavailable
	}
	p, err := h.attach(ctx, c, bridgePath(c, root))
	if err != nil {
		return nil, err
	}
	s := &Stream{hub: h, cfg: c, pipe: p, id: storage.Token(16), Sync: make(chan struct{}, 1)}
	p.mu.Lock()
	p.syncs[s.id] = s.Sync
	p.mu.Unlock()
	ok := false
	defer func() {
		if !ok {
			s.Close()
		}
	}()
	token := storage.Token(32)
	ready, err := p.request(ctx, Message{"type": "start", "stream": s.id, "token": token, "local": true, "codec": codec}, "ready", 5*time.Second)
	if err != nil || ready.Port < 1 || ready.Port > 65535 {
		return nil, unavailable
	}
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(ready.Port)))
	if err != nil {
		return nil, err
	}
	s.local = &localFrames{conn: conn, queue: make(chan localFrame, 24), waiting: true, closed: make(chan struct{}), done: make(chan struct{})}
	// The writer starts only after the token has been fully sent.
	conn.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err = io.WriteString(conn, token+"\n"); err != nil {
		close(s.local.done)
		return nil, err
	}
	go s.local.run()
	ok = true
	return s, nil
}

func (s *Stream) Push(data []byte, pts uint64, key bool) {
	if s.local == nil {
		return
	}
	if !s.local.push(localFrame{data, pts, key}) {
		select {
		case s.Sync <- struct{}{}:
		default:
		}
	}
}
