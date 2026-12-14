package main

import (
	"context"
	"encoding/binary"
	"testing"
	"time"
)

func TestDevicePipeline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	link := newDeviceLink()
	audio := make(chan []byte, hop)
	got := make(fakeRecognizer, 8)
	opened := make(chan int, 1)
	closed := make(chan struct{})
	remoteReady := make(chan struct{})
	open := func(ctx context.Context, rate int) (remoteProcessor, error) {
		opened <- rate
		select {
		case <-ctx.Done():
			return remoteProcessor{}, ctx.Err()
		case <-remoteReady:
		}
		return remoteProcessor{name: "Test GPU", close: func() { close(closed) }, process: func(raw []byte) ([]byte, error) {
			result := make([]byte, outputSize)
			result[0] = raw[0]
			return result, nil
		}}, nil
	}
	done := make(chan error, 1)
	go func() { done <- link.run(ctx, streamSpec{pairs[0], 48000}, audio, nil, got, nil, open) }()
	send := func(value byte) {
		for range hop {
			b := make([]byte, 1920)
			for i := 0; i < len(b); i += 2 {
				b[i] = value
			}
			select {
			case audio <- b:
			case <-ctx.Done():
				t.Fatal("blocked")
			}
		}
	}
	send(1)
	req := receive(t, link.requests)
	if len(req) != 25604 || req[4] != 1 || binary.LittleEndian.Uint32(req) != 1 {
		t.Fatal("format")
	}
	res := make([]byte, 4+outputSize)
	if link.accept(res) || link.accept(req) {
		t.Fatal("invalid reply accepted")
	}
	copy(res, req[:4])
	res[4] = 33
	if !link.accept(res) || link.accept(res) {
		t.Fatal("duplicate response")
	}
	if b := receive(t, got); b[0] != 33 || len(opened) != 0 {
		t.Fatal("local output")
	}
	send(2)
	late := receive(t, link.requests)
	receive(t, link.switchToModal)
	copy(res, late[:4])
	if !link.accept(res) || link.accept(res) || len(link.replies) != 0 {
		t.Fatal("late local reply must be discarded exactly once")
	}
	if len(opened) != 0 {
		t.Fatal("started before quota check")
	}
	close(link.grant)
	if receive(t, opened) != 48000 {
		t.Fatal("incorrect rate")
	}
	if receive(t, got)[0] != 0 {
		t.Fatal("replayed during interruption")
	}
	close(remoteReady)
	for value := byte(3); ; value++ {
		send(value)
		select {
		case name := <-link.online:
			if name != "Test GPU" || receive(t, got)[0] != value {
				t.Fatal("bad handoff")
			}
			send(99)
			if receive(t, got)[0] != 99 || len(opened) > 0 {
				t.Fatal("unstable fallback")
			}
			cancel()
			receive(t, done)
			receive(t, closed)
			return
		case b := <-got:
			if b[0] != 0 {
				t.Fatal("raw audio leaked")
			}
		case <-ctx.Done():
			t.Fatal("timeout")
		}
	}
}

func TestDeviceStopDuringProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	link := newDeviceLink()
	frames := make(chan []byte, hop)
	for range hop {
		frames <- make([]byte, 640)
	}
	done := make(chan error, 1)
	go func() {
		done <- link.run(ctx, streamSpec{pairs[0], 16000}, frames, nil, make(fakeRecognizer, 1), nil, nil)
	}()
	req := receive(t, link.requests)
	cancel()
	receive(t, done)
	reply := make([]byte, outputSize+4)
	copy(reply, req[:4])
	if !link.accept(reply) || len(link.replies) > 0 {
		t.Fatal("late audio")
	}
}

func TestFallbackQuota(t *testing.T) {
	f := fixtureFor(t)
	t.Setenv("MODAL_MONTHLY_MINUTES", "0")
	if f.app.reserveFallback("2026-01-01") {
		t.Fatal("disabled")
	}
	t.Setenv("MODAL_MONTHLY_MINUTES", "1")
	for range 12 {
		if !f.app.reserveFallback("2026-01-01") {
			t.Fatal("quota")
		}
	}
	if f.app.reserveFallback("2026-01-02") {
		t.Fatal("limit")
	}
	if !f.app.reserveFallback("2026-02-01") {
		t.Fatal("month")
	}
}

func TestDeviceRequiresAuthorizedGPU(t *testing.T) {
	f := fixtureFor(t)
	for _, query := range []string{"device=cpu", "device=webgpu&gpu=1", "device=invalid&gpu=1"} {
		ws := tableDial(t, f, "/stream?"+query)
		takePacket(t, ws, "error")
		ws.Close()
	}
}
