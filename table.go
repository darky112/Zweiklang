package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"
)

// The local worker holds the models in memory. Only the authenticated server
// can reach its private Unix socket. Never forward the mix on worker failure.
const separatorSocket = "/run/translater-separator/audio.sock"

var errSeparator = errors.New("separator unavailable")

type tableTranscriber struct {
	next Transcriber
	dial func(context.Context) (net.Conn, error)
}

func dialSeparator(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: time.Second}
	return d.DialContext(ctx, "unix", separatorSocket)
}

func (t tableTranscriber) Run(parent context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	conn, err := t.dial(ctx)
	if err != nil {
		return errSeparator
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	if binary.Write(conn, binary.LittleEndian, uint32(s.rate)) != nil {
		return errSeparator
	}
	var ack [4]byte
	if _, err = io.ReadFull(conn, ack[:]); err != nil || string(ack[:]) != "ZK04" {
		return errSeparator
	}

	separated := make(chan []byte, 1)
	finished := make(chan error, 1)
	go func() { finished <- t.next.Run(ctx, streamSpec{s.pair, 16000}, separated, out) }()
	// 40 browser frames make one 800 ms hop. Each output sample has
	// four interleaved little-endian PCM16 channels, silent if inactive.
	const hop = 40
	const outputSize = hop * 320 * 4 * 2
	block := make([]byte, 0, hop*2*s.rate/50)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-finished:
			return err
		case frame := <-audio:
			if len(frame) != 2*s.rate/50 || ctx.Err() != nil {
				return errSeparator
			}
			block = append(block, frame...)
			if len(block) < cap(block) {
				continue
			}
			conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
			if _, err = conn.Write(block); err != nil {
				return errSeparator
			}
			block = block[:0]
			buf := make([]byte, outputSize)
			if _, err = io.ReadFull(conn, buf); err != nil {
				return errSeparator
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-finished:
				return err
			case separated <- buf:
			}
		}
	}
}
