package main

import (
	"context"
	"encoding/binary"
	"sync"
	"time"
)

// Each browser request contains a sequence number and 800 ms of selected
// mono PCM. One response is allowed per outstanding request.
type deviceLink struct {
	requests      chan []byte
	switchToModal chan struct{}
	grant         chan struct{}
	online        chan string
	mu            sync.Mutex
	pending       uint32
	replies       chan []byte
}

func newDeviceLink() *deviceLink {
	return &deviceLink{requests: make(chan []byte), switchToModal: make(chan struct{}), grant: make(chan struct{}), online: make(chan string)}
}

func (d *deviceLink) accept(b []byte) bool {
	if len(b) != outputSize+4 {
		return false
	}
	id := binary.LittleEndian.Uint32(b)
	d.mu.Lock()
	defer d.mu.Unlock()
	if id == 0 || id != d.pending {
		return false
	}
	d.pending = 0
	// A single reply can still be in flight when the browser switches to
	// Modal. Discard it without retaining PCM or disconnecting the table.
	if d.replies != nil {
		d.replies <- b[4:]
	}
	return true
}

func (d *deviceLink) compute(ctx context.Context, id uint32, raw []byte) []byte {
	data := make([]byte, 4, 4+640*hop)
	binary.LittleEndian.PutUint32(data, id)
	size := len(raw) / hop
	for i := 0; i < len(raw); i += size {
		data = append(data, mono16(raw[i:i+size])...)
	}
	replies := make(chan []byte, 1)
	d.mu.Lock()
	d.pending, d.replies = id, replies
	d.mu.Unlock()
	sent := false
	defer func() {
		d.mu.Lock()
		if !sent {
			d.pending = 0
		}
		d.replies = nil
		d.mu.Unlock()
	}()
	timer := time.NewTimer(650 * time.Millisecond)
	defer timer.Stop()
	select {
	case d.requests <- data:
		sent = true
	case <-ctx.Done():
		return nil
	case <-timer.C:
		return nil
	}
	select {
	case reply := <-replies:
		return reply
	case <-ctx.Done():
	case <-timer.C:
	}
	return nil
}

type remoteProcessor struct {
	name    string
	process func([]byte) ([]byte, error)
	close   func()
}

func (c modalSettings) processor(ctx context.Context, rate int) (remoteProcessor, error) {
	ws, err := c.connect(ctx)
	if err != nil {
		return remoteProcessor{}, err
	}
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	closeWS := func() { stop(); ws.Close() }
	r := remoteProcessor{name: "Modal GPU", close: closeWS}
	hello := binary.LittleEndian.AppendUint32([]byte("ZK05"), uint32(rate))
	if err := modalHello(ws, hello, func(name string) { r.name = name }); err != nil {
		closeWS()
		return remoteProcessor{}, err
	}
	r.process = func(b []byte) ([]byte, error) {
		return modalExchange(ws, b, outputSize, outputSize, 1500*time.Millisecond)
	}
	return r, nil
}

// Keep a single recognition session and a single timeline. Never replay a
// block. During the cold start only silence reaches the recognizer.
func (d *deviceLink) run(parent context.Context, s streamSpec, audio <-chan []byte, out chan<- event, next Transcriber, filter *guidedFilter, open func(context.Context, int) (remoteProcessor, error)) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var id uint32
	var remote remoteProcessor
	defer func() {
		if remote.close != nil {
			remote.close()
		}
	}()
	type connection struct {
		r   remoteProcessor
		err error
	}
	var connecting chan connection
	silence := make([]byte, outputSize)
	var problem error
	err := runBlocks(ctx, s, audio, out, next, func(raw []byte) ([]byte, error) {
		if connecting == nil {
			id++
			if b := d.compute(ctx, id, raw); b != nil {
				if filter != nil {
					filter.process(raw, b)
				}
				return b, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			select {
			case d.switchToModal <- struct{}{}:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			select {
			case <-d.grant:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if filter != nil {
				filter = &guidedFilter{strength: filter.strength}
			}
			connecting = make(chan connection)
			go func() {
				r, e := open(ctx, s.rate)
				select {
				case connecting <- connection{r, e}:
				case <-ctx.Done():
					if r.close != nil {
						r.close()
					}
				}
			}()
		}
		if remote.process == nil {
			select {
			case result := <-connecting:
				if result.err != nil {
					problem = result.err
					return nil, problem
				}
				remote = result.r
				select {
				case d.online <- remote.name:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			default:
				return silence, nil
			}
		}
		b, e := remote.process(raw)
		if e == nil && filter != nil {
			filter.process(raw, b)
		}
		return b, e
	})
	if problem != nil {
		return problem
	}
	return err
}
